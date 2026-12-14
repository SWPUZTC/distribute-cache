package geecache

import (
	"context"
	"errors"
	"geecache/consistenthash"
	pb "geecache/groupcachepb"
	"log"
	"strings"
	"sync"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const defaultPeerReplicas = 50

type GRPCPool struct {
	pb.UnimplementedGroupCacheServer
	self        string
	peers       *consistenthash.Map
	mu          sync.RWMutex
	grpcGetters map[string]*grpcGetter
}

func NewGRPCPool(self string) *GRPCPool {
	return &GRPCPool{
		self: strings.TrimSpace(self),
	}
}

func (p *GRPCPool) Get(ctx context.Context, req *pb.GetRequest) (*pb.GetResponse, error) {
	groupName := req.GetGroup()
	key := req.GetKey()
	if groupName == "" || key == "" {
		return nil, status.Error(codes.InvalidArgument, "group and key must be non-empty")
	}
	group := GetGroup(groupName)
	if group == nil {
		return nil, status.Errorf(codes.NotFound, "no such group: %s", groupName)
	}
	var value ByteView
	if err := group.Get(ctx, key, ByteViewSink(&value)); err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, status.FromContextError(ctxErr).Err()
		}
		log.Printf("group get: %v", err)
		return nil, status.Error(codes.Internal, "cache lookup failed")
	}
	return &pb.GetResponse{Value: value.ByteSlice()}, nil
}

func (p *GRPCPool) Set(peers ...string) error {
	normalized := make([]string, 0, len(peers))
	getters := make(map[string]*grpcGetter, len(peers))
	seen := make(map[string]struct{}, len(peers))

	for _, raw := range peers {
		addr := strings.TrimSpace(raw)
		if addr == "" {
			_ = closeGRPCGetters(getters)
			return errors.New("geecache: empty peer address")
		}
		if _, dup := seen[addr]; dup {
			continue
		}
		seen[addr] = struct{}{}
		normalized = append(normalized, addr)
		if addr == p.self {
			continue
		}
		getter, err := newGRPCGetter(addr)
		if err != nil {
			_ = closeGRPCGetters(getters)
			return err
		}
		getters[addr] = getter
	}
	ring := consistenthash.New(defaultPeerReplicas, nil)
	ring.Add(normalized...)
	p.mu.Lock()
	oldGetters := p.grpcGetters
	p.peers = ring
	p.grpcGetters = getters
	p.mu.Unlock()
	return closeGRPCGetters(oldGetters)
}

func (p *GRPCPool) PickPeer(key string) (PeerGetter, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.peers == nil {
		return nil, false
	}
	owner := p.peers.Get(key)
	if owner == "" || owner == p.self {
		return nil, false
	}
	getter, ok := p.grpcGetters[owner]
	if !ok {
		return nil, false
	}
	return getter, true
}

func (p *GRPCPool) Close() error {
	p.mu.Lock()
	oldGetters := p.grpcGetters
	p.peers = nil
	p.grpcGetters = nil
	p.mu.Unlock()

	return closeGRPCGetters(oldGetters)
}

func closeGRPCGetters(getters map[string]*grpcGetter) error {
	var errs []error
	for _, g := range getters {
		if err := g.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
