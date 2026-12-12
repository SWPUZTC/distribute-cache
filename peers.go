package geecache

// 根据key选择负责它的远程节点
type PeerPick interface {
	// ok为true时，peer是远程节点的地址
	// ok为false时，由本机处理
	PickPeer(key string) (peer string, ok bool)
}
