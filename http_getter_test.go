package geecache

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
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

func TestHTTPGetterEscapedGroupAndKeyRoundTrip(t *testing.T) {
	groupName := uniqueGroupName(t, "team/users v1")
	wantKey := "folder/sub key 100%"

	var gotKey string
	NewGroup(groupName, 1024, GetterFunc(func(ctx context.Context, key string, dest Sink) error {
		gotKey = key
		return dest.SetString("found:" + key)
	}))

	srv := httptest.NewServer(NewHTTPPool("http://peer.test"))
	defer srv.Close()

	client := &httpGetter{baseURL: srv.URL}
	value, err := client.Get(t.Context(), groupName, wantKey)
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

func TestHTTPGetterNon200DrainsBodyForKeepAlive(t *testing.T) {
	var count atomic.Int32
	var firstAddr, secondAddr string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if count.Add(1) == 1 {
			firstAddr = r.RemoteAddr
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(strings.Repeat("x", 256)))
			return
		}
		secondAddr = r.RemoteAddr
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	client := &httpGetter{baseURL: srv.URL}
	if _, err := client.Get(t.Context(), "g", "k1"); err == nil {
		t.Fatal("expected error for 500 response")
	}

	val, err := client.Get(t.Context(), "g", "k2")
	if err != nil {
		t.Fatalf("second Get failed: %v", err)
	}
	if val.String() != "ok" {
		t.Fatalf("second Get = %q, want %q", val.String(), "ok")
	}
	if firstAddr == "" || firstAddr != secondAddr {
		t.Fatalf("connection was not reused after 500 response: first=%q second=%q", firstAddr, secondAddr)
	}
}
