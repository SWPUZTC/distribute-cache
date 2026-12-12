package geecache

import (
	"log"
	"net/http"
	"strings"
)

// HTTP 服务对外提供缓存查询的默认路径
const defaultBasePath = "/_groupcache/"

// TODO: 后续实现一致性数据、当前节点地址、其他节点地址
type HTTPPool struct{}

func (*HTTPPool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path, ok := strings.CutPrefix(r.URL.Path, defaultBasePath)
	if !ok {
		http.NotFound(w, r)
		return
	}

	// 当前缓存服务只提供查询功能
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 解析当前缓存名称和key值
	groupName, key, ok := strings.Cut(path, "/")
	if !ok || groupName == "" || key == "" {
		http.Error(w, "expected /_groupcache/<group>/<key>", http.StatusBadRequest)
		return
	}

	// 根据缓存名称，找到已注册的Group
	group := GetGroup(groupName)
	if group == nil {
		http.Error(w, "no such group", http.StatusNotFound)
		return
	}

	// 使用ByteViewSink接受查询结果
	var value ByteView

	if err := group.Get(r.Context(), key, ByteViewSink(&value)); err != nil {
		log.Printf("group.Get: %v", err)
		http.Error(w, "cache lookup failed", http.StatusInternalServerError)
		return
	}

	// 将缓存内容直接写入到http响应中
	w.Header().Set("Content-Type", "application/octet-stream")
	if _, err := value.WriteTo(w); err != nil {
		log.Printf("write response: %v", err)
	}
}
