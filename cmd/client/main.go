package main

import (
	"context"
	"flag"
	"fmt"
	pb "geecache/groupcachepb"
	"log"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8001", "目标节点地址")
	group := flag.String("group", "userNames", "缓存组名称")
	key := flag.String("key", "user:1", "查询的键")
	timeout := flag.Duration("timeout", 3*time.Second, "请求超时时间")
	flag.Parse()

	conn, err := grpc.NewClient(
		*addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		log.Fatalf("创建 gRPC 客户端失败: %v", err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	client := pb.NewGroupCacheClient(conn)
	resp, err := client.Get(ctx, &pb.GetRequest{
		Group: *group,
		Key:   *key,
	})
	if err != nil {
		log.Fatalf("查询失败: %v", err)
	}
	fmt.Println(string(resp.GetValue()))
}
