package main

import (
	"context"
	"errors"
	"flag"
	"geecache"
	pb "geecache/groupcachepb"
	"log"
	"net"
	"os/signal"
	"slices"
	"syscall"

	"google.golang.org/grpc"
)

func main() {
	// 模拟数据库
	users := map[string]string{
		"user:1": "Tom",
		"user:2": "Jack",
	}

	addr := flag.String("addr", "127.0.0.1:8001", "本地监听地址")
	flag.Parse()

	nodes := []string{
		"127.0.0.1:8001",
		"127.0.0.1:8002",
		"127.0.0.1:8003",
	}

	if !slices.Contains(nodes, *addr) {
		log.Fatalf("节点列表中没有本机地址 %s", *addr)
	}

	pool := geecache.NewGRPCPool(*addr)
	if err := pool.Set(nodes...); err != nil {
		log.Fatalf("初始化节点列表失败: %v", err)
	}
	defer pool.Close()

	g := geecache.NewGroup("userNames", 1024, geecache.GetterFunc(func(ctx context.Context, key string, dest geecache.Sink) error {
		log.Printf("查询数据库: %q", key)
		name, ok := users[key]
		if !ok {
			return errors.New("user not found")
		}
		return dest.SetString(name)
	}))
	g.RegisterPeers(pool)

	lis, err := net.Listen("tcp", *addr)
	if err != nil {
		log.Fatalf("监听 %s 失败: %v", *addr, err)
	}

	srv := grpc.NewServer()
	pb.RegisterGroupCacheServer(srv, pool)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		<-ctx.Done()
		srv.GracefulStop()
	}()

	log.Printf("gRPC 缓存节点启动: %s", *addr)
	if err := srv.Serve(lis); err != nil {
		log.Fatalf("gRPC 服务异常退出: %v", err)
	}
}
