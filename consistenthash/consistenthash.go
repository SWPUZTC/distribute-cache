package consistenthash

import (
	"hash/crc32"
	"sort"
	"strconv"
)

type Hash func(data []byte) uint32 // 哈希函数

type Map struct {
	hash     Hash
	replicas int            // 用于产生虚拟节点，例如：A -> 0A 1A 3A 三者算出来的hash对应到keys中的A
	keys     []int          // 我们通过哈希函数计算出来的hash值（所有虚拟节点），切片里面的内容由小到大排序
	hashMap  map[int]string // 维护虚拟节点与真实节点的对照关系表
}

func New(replicas int, fn Hash) *Map {
	m := &Map{
		replicas: replicas,
		hash:     fn,
		hashMap:  make(map[int]string),
	}
	if m.hash == nil {
		m.hash = crc32.ChecksumIEEE // 设置默认的哈希函数
	}
	return m
}

func (m *Map) IsEmpty() bool {
	return len(m.hashMap) == 0
}

func (m *Map) Add(keys ...string) {
	for _, key := range keys {
		for i := range m.replicas {
			hash := int(m.hash([]byte(strconv.Itoa(i) + key)))
			m.keys = append(m.keys, hash)
			m.hashMap[hash] = key
		}
	}
	sort.Ints(m.keys)
}

func (m *Map) Get(key string) string {
	if m.IsEmpty() {
		return ""
	}
	// 获取 hash 值
	hash := int(m.hash([]byte(key)))
	// 找到第一个大于等于这个hash值的物理主机节点
	idx := sort.Search(len(m.keys), func(i int) bool { return m.keys[i] >= hash })
	if idx == len(m.keys) {
		idx = 0
	}
	return m.hashMap[m.keys[idx]]
}
