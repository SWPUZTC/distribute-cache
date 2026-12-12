package geecache

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHTTPGetter(t *testing.T) {
	// 模拟远程节点 A
	a := httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			// 检查客户端发来的请求
			if r.Method != http.MethodGet ||
				r.URL.Path != "/_groupcache/userNames/user:1" {
				http.NotFound(w, r)
				return
			}

			w.Write([]byte("Tom"))
		},
	))
	defer a.Close()

	// 创建访问节点 A 的客户端
	client := &httpGetter{
		baseURL: a.URL,
	}

	// 测试正常获取缓存数据
	value, err := client.Get(
		t.Context(),
		"userNames",
		"user:1",
	)
	if err != nil {
		t.Fatal(err)
	}

	if value.String() != "Tom" {
		t.Fatalf("got %q, want Tom", value.String())
	}

	// 测试远程节点返回 404 的情况
	_, err = client.Get(t.Context(), "missing", "user:1")
	if err == nil {
		t.Fatal("不应把 404 响应当成缓存值")
	}
}
