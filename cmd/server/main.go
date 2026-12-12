package main

import (
	"context"
	"errors"
	"flag"
	"geecache"
	"log"
	"net/http"
	"slices"
)

func main() {
	// 模拟数据库
	users := map[string]string{
		"user:1": "Tom",
		"user:2": "Jack",
	}

	addr := flag.String("addr", "127.0.0.1:8001", "本地监听地址")
	flag.Parse()
	self := "http://" + *addr
	nodes := []string{
		"http://127.0.0.1:8001",
		"http://127.0.0.1:8002",
		"http://127.0.0.1:8003",
	}

	if !slices.Contains(nodes, self) {
		log.Fatalf("节点列表中没有本机地址 %s", self)
	}

	pool := geecache.NewHTTPPool(self)
	pool.Set(nodes...)

	// 创建用户缓存，容量为1024字节
	g := geecache.NewGroup("userNames", 1024, geecache.GetterFunc(func(ctx context.Context, key string, dest geecache.Sink) error {
		log.Printf("查询数据库: %q", key)
		name, ok := users[key]
		if !ok {
			return errors.New("user not found")
		}
		return dest.SetString(name)
	}))
	g.RegisterPeers(pool)

	// 启动服务
	log.Fatal(http.ListenAndServe(*addr, pool))
}
