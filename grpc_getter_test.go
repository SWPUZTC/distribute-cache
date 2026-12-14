package geecache

import (
	"context"
	"net"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGRPCGetterRoundTripWithSpecialCharacters(t *testing.T) {
	groupName := uniqueGroupName(t, "team/users v1")
	wantKey := "folder/sub key 100%"

	var gotKey string
	NewGroup(groupName, 1024, GetterFunc(func(ctx context.Context, key string, dest Sink) error {
		gotKey = key
		return dest.SetString("found:" + key)
	}))

	pool := NewGRPCPool("127.0.0.1:0")
	t.Cleanup(func() { _ = pool.Close() })
	addr := startTestGRPCServer(t, pool)

	getter, err := newGRPCGetter(addr)
	if err != nil {
		t.Fatalf("newGRPCGetter(%q): %v", addr, err)
	}
	t.Cleanup(func() { _ = getter.Close() })

	value, err := getter.Get(t.Context(), groupName, wantKey)
	if err != nil {
		t.Fatalf("Get(%q, %q) failed: %v", groupName, wantKey, err)
	}
	if gotKey != wantKey {
		t.Fatalf("server decoded key %q, want %q", gotKey, wantKey)
	}
	if want := "found:" + wantKey; value.String() != want {
		t.Fatalf("value = %q, want %q", value.String(), want)
	}
}

func TestGRPCGetterErrors(t *testing.T) {
	if _, err := newGRPCGetter(""); err == nil {
		t.Fatal("newGRPCGetter empty addr succeeded, want error")
	}

	pool := NewGRPCPool("127.0.0.1:0")
	t.Cleanup(func() { _ = pool.Close() })
	addr := startTestGRPCServer(t, pool)

	getter, err := newGRPCGetter(addr)
	if err != nil {
		t.Fatalf("newGRPCGetter(%q): %v", addr, err)
	}
	t.Cleanup(func() { _ = getter.Close() })

	_, err = getter.Get(t.Context(), uniqueGroupName(t, "missing"), "k1")
	if got := status.Code(err); got != codes.NotFound {
		t.Fatalf("missing group status = %v (err=%v), want %v", got, err, codes.NotFound)
	}

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closedAddr := lis.Addr().String()
	_ = lis.Close()

	deadGetter, err := newGRPCGetter(closedAddr)
	if err != nil {
		t.Fatalf("newGRPCGetter(%q): %v", closedAddr, err)
	}
	t.Cleanup(func() { _ = deadGetter.Close() })

	if _, err := deadGetter.Get(t.Context(), "any", "k1"); err == nil {
		t.Fatal("Get against closed port succeeded, want error")
	}
}
