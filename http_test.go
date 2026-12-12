package geecache

import "testing"

func TestPickPeer(t *testing.T) {
	const (
		a = "http://127.0.0.1:8001"
		b = "http://127.0.0.1:8002"
		c = "http://127.0.0.1:8003"
	)

	// 分别模拟当前节点为 A、B、C
	for _, self := range []string{a, b, c} {
		pool := NewHTTPPool(self)

		// 每个节点维护相同的哈希环
		pool.Set(a, b, c)

		// 查询相同的 key
		peer, ok := pool.PickPeer("user:1")

		t.Logf("self=%s peer=%q ok=%t", self, peer, ok)

		// 在当前哈希配置下，user:1 归节点 A 负责
		if self == a {
			if ok || peer != nil {
				t.Error("A 应该在本地处理")
			}
			continue
		}
		client, isHTTP := peer.(*httpGetter)
		if !ok || !isHTTP || client == nil || client.baseURL != a {
			t.Errorf("%s 应该选中A", self)
		}
	}
}
