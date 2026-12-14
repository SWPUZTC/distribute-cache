package geecache

import (
	"geecache/consistenthash"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const (
	// HTTP 服务对外提供缓存查询的默认路径
	defaultBasePath = "/_groupcache/"
	// 每个物理节点对应的虚拟节点数量
	defaultReplicas = 50
)

type HTTPPool struct {
	// 当前节点的地址
	self string
	// 保护peers的并发访问
	mu sync.RWMutex
	// 维护集群中所有节点的一致性哈希环
	peers *consistenthash.Map
	//维护节点地址与HTTP客户端的映射关系
	httpGetters map[string]*httpGetter
}

func NewHTTPPool(self string) *HTTPPool {
	return &HTTPPool{
		self: strings.TrimRight(self, "/"),
	}
}

func parseCachePath(escapedPath string) (groupName, key string, ok bool) {
	rawGroup, rawKey, found := strings.Cut(escapedPath, "/")
	if !found || rawGroup == "" || rawKey == "" {
		return "", "", false
	}
	groupName, err := url.PathUnescape(rawGroup)
	if err != nil || groupName == "" {
		return "", "", false
	}
	key, err = url.PathUnescape(rawKey)
	if err != nil || key == "" {
		return "", "", false
	}
	return groupName, key, true
}

func (*HTTPPool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rawPath, ok := strings.CutPrefix(r.URL.EscapedPath(), defaultBasePath)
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
	groupName, key, ok := parseCachePath(rawPath)
	if !ok {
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

func (p *HTTPPool) Set(peers ...string) {
	normalized := make([]string, len(peers))
	getters := make(map[string]*httpGetter, len(peers))
	for i, addr := range peers {
		base := strings.TrimRight(addr, "/")
		normalized[i] = base
		getters[base] = &httpGetter{
			baseURL: base,
		}
	}
	ring := consistenthash.New(defaultReplicas, nil)
	ring.Add(normalized...)
	p.mu.Lock()
	p.peers = ring
	p.httpGetters = getters
	p.mu.Unlock()
}

func (p *HTTPPool) PickPeer(key string) (PeerGetter, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	// 1.尚未配置节点列表，由本机处理
	if p.peers == nil {
		return nil, false
	}

	// 2.使用一致性哈希算法计算key所属的节点
	owner := p.peers.Get(key)
	// 3.哈希环为空或者当前节点就是负责该key的节点
	if owner == "" || owner == p.self {
		return nil, false
	}
	return p.httpGetters[owner], true
}
