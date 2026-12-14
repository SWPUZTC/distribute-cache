package geecache

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

var peerClient = &http.Client{
	Timeout: 3 * time.Second,
}

type httpGetter struct {
	baseURL string
}

func (h *httpGetter) Get(ctx context.Context, group, key string) (ByteView, error) {
	//1. 构建远程节点的缓存查询URL
	u := h.baseURL + defaultBasePath + url.PathEscape(group) + "/" + url.PathEscape(key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return ByteView{}, err
	}
	resp, err := peerClient.Do(req)
	if err != nil {
		return ByteView{}, err
	}
	defer resp.Body.Close()
	// 2.检查远程节点返回的HTTP状态码
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return ByteView{}, fmt.Errorf("peer %s: %s", h.baseURL, resp.Status)
	}
	// 3.读取远程节点返回的缓存内容
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return ByteView{}, err
	}
	return ByteView{b: data}, nil
}
