package geecache

import (
	"context"
	"errors"
	"geecache/singleflight"
	"log"
	"sync"
	"sync/atomic"
)

// 用于定义缓存不存在的时候，查询数据的回调函数
type Getter interface {
	Get(ctx context.Context, key string, dest Sink) error
}

type GetterFunc func(ctx context.Context, key string, dest Sink) error

func (f GetterFunc) Get(ctx context.Context, key string, dest Sink) error {
	return f(ctx, key, dest)
}

var (
	mu     sync.RWMutex
	groups = make(map[string]*Group)
)

func GetGroup(name string) *Group {
	mu.RLock()
	g := groups[name]
	mu.RUnlock()
	return g
}

func NewGroup(name string, cacheBytes int64, getter Getter) *Group {
	if getter == nil {
		panic("nil Getter")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, dup := groups[name]; dup {
		panic("duplicate registration of group " + name)
	}
	g := &Group{
		name:       name,
		getter:     getter,
		cacheBytes: cacheBytes,
	}
	groups[name] = g
	return g
}

type Group struct {
	name       string
	getter     Getter
	cacheBytes int64
	mainCache  cache
	peers      atomic.Pointer[PeerPick]
	loadGroup  singleflight.Group
}

func (g *Group) Name() string {
	return g.name
}

func (g *Group) Get(ctx context.Context, key string, dest Sink) error {
	if dest == nil {
		return errors.New("groupcache: nil dest Sink")
	}
	if value, ok := g.lookupCache(key); ok {
		return setSinkView(dest, value)
	}
	value, destPopulated, err := g.load(ctx, key, dest)
	if err != nil {
		return err
	}
	if destPopulated {
		return nil
	}
	return setSinkView(dest, value)
}

func (g *Group) load(ctx context.Context, key string, dest Sink) (value ByteView, destPopulated bool, err error) {
	viewi, err := g.loadGroup.Do(key, func() (any, error) {
		if value, ok := g.lookupCache(key); ok {
			return value, nil
		}
		if peers := g.peers.Load(); peers != nil {
			if peer, ok := (*peers).PickPeer(key); ok {
				value, err := peer.Get(ctx, g.name, key)
				if err == nil {
					return value, nil
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				log.Printf("远程查询失败，改为本地加载: %v", err)
			}
		}
		value, err := g.getLocally(ctx, key, dest)
		if err != nil {
			return nil, err
		}
		destPopulated = true
		g.populateCache(key, value, &g.mainCache)
		return value, nil
	})
	if err == nil {
		value = viewi.(ByteView)
	}
	return
}

func (g *Group) getLocally(ctx context.Context, key string, dest Sink) (ByteView, error) {
	if err := g.getter.Get(ctx, key, dest); err != nil {
		return ByteView{}, err
	}
	return dest.view()
}

func (g *Group) lookupCache(key string) (ByteView, bool) {
	if g.cacheBytes <= 0 {
		return ByteView{}, false
	}
	return g.mainCache.get(key)
}

func (g *Group) populateCache(key string, value ByteView, c *cache) {
	if g.cacheBytes <= 0 {
		return
	}
	c.add(key, value)
	for c.bytes() > g.cacheBytes && c.items() > 0 {
		c.removeOldest()
	}
}

func (g *Group) RegisterPeers(peers PeerPick) {
	if peers == nil {
		panic("RegisterPeers called with nil PeerPick")
	}
	if !g.peers.CompareAndSwap(nil, &peers) {
		panic("RegisterPeers called more than once")
	}
}
