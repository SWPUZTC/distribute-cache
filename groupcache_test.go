package geecache

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestGroupCoalescesMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// 记录数据库实际查询次数
		var calls atomic.Int32

		// 控制数据库何时返回结果
		release := make(chan struct{})

		// 创建独立的缓存组
		g := &Group{
			name:       "userNames",
			cacheBytes: 1024,

			getter: GetterFunc(
				func(ctx context.Context, key string, dest Sink) error {
					calls.Add(1)

					// 模拟数据库查询尚未完成
					<-release

					return dest.SetString("Tom")
				},
			),
		}

		var wg sync.WaitGroup

		// 模拟 32 个并发请求
		for range 32 {
			wg.Go(func() {
				// 每个请求拥有独立的目标变量
				var name string

				err := g.Get(
					t.Context(),
					"user:1",
					StringSink(&name),
				)

				if err != nil || name != "Tom" {
					t.Errorf("got %q, err=%v", name, err)
				}
			})
		}

		// 等待所有请求进入阻塞状态
		synctest.Wait()

		// 允许数据库返回结果
		close(release)

		// 等待所有请求执行完成
		wg.Wait()

		// 验证数据库只被查询了一次
		if n := calls.Load(); n != 1 {
			t.Fatalf("回源 %d 次，期望 1 次", n)
		}
	})
}
