package geecache

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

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

func TestHTTPPoolServeHTTPStatusCodes(t *testing.T) {
	groupName := uniqueGroupName(t, "group")
	NewGroup(groupName, 1024, GetterFunc(func(ctx context.Context, key string, dest Sink) error {
		if key == "fail" {
			return errors.New("backing store error")
		}
		return dest.SetString("val:" + key)
	}))

	pool := NewHTTPPool("http://127.0.0.1:8001")

	cases := []struct {
		name            string
		method          string
		target          string
		wantStatus      int
		wantAllow       string
		wantContentType string
		wantBody        string
	}{
		{
			name:       "wrong base path",
			method:     http.MethodGet,
			target:     "/other/" + groupName + "/good",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "non-GET method",
			method:     http.MethodPost,
			target:     defaultBasePath + groupName + "/good",
			wantStatus: http.StatusMethodNotAllowed,
			wantAllow:  http.MethodGet,
		},
		{
			name:       "malformed empty path",
			method:     http.MethodGet,
			target:     defaultBasePath,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed missing key separator",
			method:     http.MethodGet,
			target:     defaultBasePath + groupName,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed empty key",
			method:     http.MethodGet,
			target:     defaultBasePath + groupName + "/",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "malformed empty group",
			method:     http.MethodGet,
			target:     defaultBasePath + "/good",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unknown group",
			method:     http.MethodGet,
			target:     defaultBasePath + uniqueGroupName(t, "unknown") + "/good",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "getter error",
			method:     http.MethodGet,
			target:     defaultBasePath + groupName + "/fail",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:            "success",
			method:          http.MethodGet,
			target:          defaultBasePath + groupName + "/good",
			wantStatus:      http.StatusOK,
			wantContentType: "application/octet-stream",
			wantBody:        "val:good",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.target, nil)
			rec := httptest.NewRecorder()
			pool.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantAllow != "" {
				if got := rec.Header().Get("Allow"); got != tc.wantAllow {
					t.Errorf("Allow header = %q, want %q", got, tc.wantAllow)
				}
			}
			if tc.wantContentType != "" {
				if got := rec.Header().Get("Content-Type"); got != tc.wantContentType {
					t.Errorf("Content-Type = %q, want %q", got, tc.wantContentType)
				}
			}
			if tc.wantBody != "" && rec.Body.String() != tc.wantBody {
				t.Errorf("body = %q, want %q", rec.Body.String(), tc.wantBody)
			}
		})
	}
}

func TestHTTPPoolTrailingSlashNormalization(t *testing.T) {
	const (
		a = "http://127.0.0.1:8001"
		b = "http://127.0.0.1:8002"
		c = "http://127.0.0.1:8003"
	)

	selfPool := NewHTTPPool(a + "/")
	selfPool.Set(a, b+"/", c+"///")
	if peer, ok := selfPool.PickPeer("user:1"); ok || peer != nil {
		t.Fatalf("owner with trailing slash self picked remote peer (%v, %t), want (nil, false)", peer, ok)
	}

	groupName := uniqueGroupName(t, "group")
	NewGroup(groupName, 1024, GetterFunc(func(ctx context.Context, key string, dest Sink) error {
		return dest.SetString("served:" + key)
	}))

	remoteSrv := httptest.NewServer(NewHTTPPool("http://remote.test/"))
	defer remoteSrv.Close()

	localPool := NewHTTPPool("http://local.test/")
	localPool.Set("http://local.test/", remoteSrv.URL+"/")

	key := findRemoteKey(t, localPool)
	peer, ok := localPool.PickPeer(key)
	if !ok {
		t.Fatalf("PickPeer(%q) returned false", key)
	}

	got, err := peer.Get(t.Context(), groupName, key)
	if err != nil {
		t.Fatalf("peer.Get(%q) with trailing-slash peer config failed: %v", key, err)
	}
	if want := "served:" + key; got.String() != want {
		t.Fatalf("peer.Get(%q) = %q, want %q", key, got.String(), want)
	}
}
