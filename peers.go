package geecache

import "context"

// 定义如何从远程节点获取缓存数据
type PeerGetter interface {
	Get(ct context.Context, group, key string) (ByteView, error)
}

// 根据key选择负责它的远程节点
type PeerPick interface {
	// ok为true时，peer是远程节点的地址
	// ok为false时，由本机处理
	PickPeer(key string) (peer PeerGetter, ok bool)
}
