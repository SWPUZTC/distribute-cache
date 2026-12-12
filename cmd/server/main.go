package main

import (
	"context"
	"errors"
	"geecache"
	"log"
	"net/http"
)

func main() {
	// 模拟数据库
	users := map[string]string{
		"user:1": "Tom",
		"user:2": "Jack",
	}

	// 创建用户缓存，容量为1024字节
	geecache.NewGroup("userNames", 1024, geecache.GetterFunc(func(ctx context.Context, key string, dest geecache.Sink) error {
		log.Printf("查询数据库: %q", key)
		name, ok := users[key]
		if !ok {
			return errors.New("user not found")
		}
		return dest.SetString(name)
	}))

	// 启动服务
	log.Fatal(http.ListenAndServe("127.0.0.1:8000", &geecache.HTTPPool{}))
}
