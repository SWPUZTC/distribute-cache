package geecache

import (
	"context"
	"errors"
	pb "geecache/groupcachepb"
	"net"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func startTestGRPCServer(t *testing.T, svc pb.GroupCacheServer) string {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	pb.RegisterGroupCacheServer(srv, svc)
	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})
	return lis.Addr().String()
}

func TestGRPCPoolPickPeer(t *testing.T) {
	nodes := []string{"127.0.0.1:8001", "127.0.0.1:8002", "127.0.0.1:8003"}

	var owner string
	var owners int
	for _, self := range nodes {
		pool := NewGRPCPool(self)
		t.Cleanup(func() { _ = pool.Close() })
		if err := pool.Set(nodes...); err != nil {
			t.Fatalf("Set(%v) failed: %v", nodes, err)
		}

		peer, ok := pool.PickPeer("user:1")
		if !ok {
			if peer != nil {
				t.Fatalf("self=%s returned ok=false with non-nil peer %v", self, peer)
			}
			owners++
			owner = self
			continue
		}
		client, isGRPC := peer.(*grpcGetter)
		if !isGRPC || client == nil {
			t.Fatalf("self=%s got unexpected peer type %T", self, peer)
		}
		if owner != "" && client.addr != owner {
			t.Errorf("self=%s picked %q, want owner %q", self, client.addr, owner)
		}
		owner = client.addr
	}
	if owners != 1 {
		t.Fatalf("expected exactly 1 local owner, got %d", owners)
	}
}

func TestGRPCPoolGetStatusCodes(t *testing.T) {
	groupName := uniqueGroupName(t, "grpc-status")
	NewGroup(groupName, 1024, GetterFunc(func(ctx context.Context, key string, dest Sink) error {
		if key == "fail" {
			return errors.New("backing store error")
		}
		return dest.SetString("val:" + key)
	}))

	pool := NewGRPCPool("127.0.0.1:0")
	t.Cleanup(func() { _ = pool.Close() })
	addr := startTestGRPCServer(t, pool)

	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := pb.NewGroupCacheClient(conn)

	cases := []struct {
		name     string
		req      *pb.GetRequest
		wantCode codes.Code
		wantVal  string
	}{
		{
			name:     "empty group",
			req:      &pb.GetRequest{Group: "", Key: "good"},
			wantCode: codes.InvalidArgument,
		},
		{
			name:     "empty key",
			req:      &pb.GetRequest{Group: groupName, Key: ""},
			wantCode: codes.InvalidArgument,
		},
		{
			name:     "unknown group",
			req:      &pb.GetRequest{Group: uniqueGroupName(t, "missing"), Key: "good"},
			wantCode: codes.NotFound,
		},
		{
			name:     "getter error",
			req:      &pb.GetRequest{Group: groupName, Key: "fail"},
			wantCode: codes.Internal,
		},
		{
			name:     "success",
			req:      &pb.GetRequest{Group: groupName, Key: "good"},
			wantCode: codes.OK,
			wantVal:  "val:good",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := client.Get(t.Context(), tc.req)
			if got := status.Code(err); got != tc.wantCode {
				t.Fatalf("status code = %v (err=%v), want %v", got, err, tc.wantCode)
			}
			if tc.wantCode == codes.OK && string(resp.GetValue()) != tc.wantVal {
				t.Errorf("value = %q, want %q", resp.GetValue(), tc.wantVal)
			}
		})
	}
}

func TestGRPCPoolSetAndClose(t *testing.T) {
	const self = "127.0.0.1:9001"
	pool := NewGRPCPool(self)

	if peer, ok := pool.PickPeer("k1"); ok || peer != nil {
		t.Fatalf("empty pool PickPeer = (%v, %t), want (nil, false)", peer, ok)
	}

	if err := pool.Set(self, "127.0.0.1:9002", "127.0.0.1:9002"); err != nil {
		t.Fatalf("initial Set failed: %v", err)
	}
	if err := pool.Set(self, ""); err == nil {
		t.Fatal("Set with empty address succeeded, want error")
	}

	if err := pool.Set(self, "127.0.0.1:9003"); err != nil {
		t.Fatalf("replacement Set failed: %v", err)
	}
	if err := pool.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if peer, ok := pool.PickPeer("k1"); ok || peer != nil {
		t.Fatalf("closed pool PickPeer = (%v, %t), want (nil, false)", peer, ok)
	}
}
