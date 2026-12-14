package geecache

import (
	"context"
	"errors"
	pb "geecache/groupcachepb"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

const defaultRPCTimeout = 3 * time.Second

// 一台服务器（client）节点对addr进行远程调用
type grpcGetter struct {
	addr   string
	conn   *grpc.ClientConn
	client pb.GroupCacheClient
}

func newGRPCGetter(addr string) (*grpcGetter, error) {
	if addr == "" {
		return nil, errors.New("geecache: empty peer address")
	}
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, err
	}
	return &grpcGetter{
		addr:   addr,
		conn:   conn,
		client: pb.NewGroupCacheClient(conn),
	}, nil
}

// 调用远程节点的cache服务
func (h *grpcGetter) Get(ctx context.Context, group, key string) (ByteView, error) {
	callCtx, cancel := context.WithTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := h.client.Get(callCtx, &pb.GetRequest{
		Group: group,
		Key:   key,
	})
	if err != nil {
		return ByteView{}, err
	}
	return ByteView{b: resp.GetValue()}, nil
}

func (h *grpcGetter) Close() error {
	if h == nil || h.conn == nil {
		return nil
	}
	return h.conn.Close()
}
