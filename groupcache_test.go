package geecache

import (
	"context"
	"errors"
	"fmt"
	pb "geecache/groupcachepb"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGroupCoalescesMiss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// 记录数据库实际查询次数
		var calls atomic.Int32

		// 控制数据库何时返回结果
		release := make(chan struct{})

		// 创建独立的缓存组
		g := &Group{
			name:       "userNames",
			cacheBytes: 1024,

			getter: GetterFunc(
				func(ctx context.Context, key string, dest Sink) error {
					calls.Add(1)

					// 模拟数据库查询尚未完成
					<-release

					return dest.SetString("Tom")
				},
			),
		}

		var wg sync.WaitGroup

		// 模拟 32 个并发请求
		for range 32 {
			wg.Go(func() {
				// 每个请求拥有独立的目标变量
				var name string

				err := g.Get(
					t.Context(),
					"user:1",
					StringSink(&name),
				)

				if err != nil || name != "Tom" {
					t.Errorf("got %q, err=%v", name, err)
				}
			})
		}

		// 等待所有请求进入阻塞状态
		synctest.Wait()

		// 允许数据库返回结果
		close(release)

		// 等待所有请求执行完成
		wg.Wait()

		// 验证数据库只被查询了一次
		if n := calls.Load(); n != 1 {
			t.Fatalf("回源 %d 次，期望 1 次", n)
		}
	})
}

type countingSink struct {
	inner  Sink
	writes atomic.Int32
}

func (s *countingSink) SetString(v string) error {
	s.writes.Add(1)
	return s.inner.SetString(v)
}

func (s *countingSink) SetBytes(v []byte) error {
	s.writes.Add(1)
	return s.inner.SetBytes(v)
}

func (s *countingSink) view() (ByteView, error) {
	return s.inner.view()
}

func findRemoteKey(t *testing.T, picker PeerPick) string {
	t.Helper()
	for i := range 10000 {
		key := fmt.Sprintf("remote-key-%d", i)
		if _, ok := picker.PickPeer(key); ok {
			return key
		}
	}
	t.Fatal("failed to find a key routed to a remote peer")
	return ""
}

type stubGRPCServer struct {
	pb.UnimplementedGroupCacheServer
	get func(context.Context, *pb.GetRequest) (*pb.GetResponse, error)
}

func (s *stubGRPCServer) Get(ctx context.Context, req *pb.GetRequest) (*pb.GetResponse, error) {
	return s.get(ctx, req)
}

var testGroupSeq atomic.Int64

func uniqueGroupName(t *testing.T, label string) string {
	t.Helper()
	return fmt.Sprintf("%s-%s-%d", t.Name(), label, testGroupSeq.Add(1))
}

func assertPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s did not panic", name)
		}
	}()
	fn()
}

func TestGroupRegistrationAndLookup(t *testing.T) {
	name := uniqueGroupName(t, "primary")
	getter := GetterFunc(func(ctx context.Context, key string, dest Sink) error {
		return dest.SetString(key)
	})

	g := NewGroup(name, 1024, getter)
	if g.Name() != name {
		t.Errorf("Name() = %q, want %q", g.Name(), name)
	}
	if got := GetGroup(name); got != g {
		t.Errorf("GetGroup(%q) = %p, want %p", name, got, g)
	}
	if got := GetGroup(uniqueGroupName(t, "missing")); got != nil {
		t.Errorf("GetGroup(missing) = %p, want nil", got)
	}

	assertPanics(t, "NewGroup with nil getter", func() {
		NewGroup(uniqueGroupName(t, "nil-getter"), 1024, nil)
	})
	assertPanics(t, "duplicate NewGroup", func() {
		NewGroup(name, 1024, getter)
	})
}

func TestGroupNilSinkAndGetterErrorNotCached(t *testing.T) {
	sentinel := errors.New("db unavailable")
	var calls atomic.Int32
	fail := true

	g := &Group{
		name:       t.Name(),
		cacheBytes: 1024,
		getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
			calls.Add(1)
			if fail {
				return sentinel
			}
			return dest.SetString("ok:" + key)
		}),
	}

	if err := g.Get(t.Context(), "k1", nil); err == nil {
		t.Fatal("Get with nil Sink succeeded, want error")
	}
	if calls.Load() != 0 {
		t.Fatalf("nil Sink called getter %d times, want 0", calls.Load())
	}

	var got string
	err := g.Get(t.Context(), "k1", StringSink(&got))
	if !errors.Is(err, sentinel) {
		t.Fatalf("first Get error = %v, want %v", err, sentinel)
	}

	fail = false
	if err := g.Get(t.Context(), "k1", StringSink(&got)); err != nil {
		t.Fatalf("retry Get after error failed: %v", err)
	}
	if got != "ok:k1" {
		t.Fatalf("retry Get = %q, want %q", got, "ok:k1")
	}
	if calls.Load() != 2 {
		t.Fatalf("getter calls = %d, want 2", calls.Load())
	}
}

func TestGroupCacheHitCrossFormatAndContext(t *testing.T) {
	type ctxKey struct{}

	var calls atomic.Int32
	var seenCtxVal any
	g := &Group{
		name:       t.Name(),
		cacheBytes: 1024,
		getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
			calls.Add(1)
			seenCtxVal = ctx.Value(ctxKey{})
			if key == "str" {
				return dest.SetString("string-value")
			}
			buf := []byte("bytes-value")
			if err := dest.SetBytes(buf); err != nil {
				return err
			}
			buf[0] = 'X'
			return nil
		}),
	}

	ctx := context.WithValue(t.Context(), ctxKey{}, "trace-42")
	var gotStr string
	if err := g.Get(ctx, "str", StringSink(&gotStr)); err != nil {
		t.Fatalf("Get(str) failed: %v", err)
	}
	if gotStr != "string-value" {
		t.Fatalf("Get(str) = %q, want %q", gotStr, "string-value")
	}
	if seenCtxVal != "trace-42" {
		t.Fatalf("getter saw ctx value %v, want %q", seenCtxVal, "trace-42")
	}

	var gotView ByteView
	if err := g.Get(t.Context(), "str", ByteViewSink(&gotView)); err != nil {
		t.Fatalf("cached Get(str) into ByteViewSink failed: %v", err)
	}
	if gotView.String() != "string-value" || calls.Load() != 1 {
		t.Fatalf("cached Get(str) = %q (calls=%d), want %q (calls=1)", gotView.String(), calls.Load(), "string-value")
	}

	var bytesView ByteView
	if err := g.Get(t.Context(), "bin", ByteViewSink(&bytesView)); err != nil {
		t.Fatalf("Get(bin) failed: %v", err)
	}
	if bytesView.String() != "bytes-value" {
		t.Fatalf("Get(bin) after getter buffer mutation = %q, want %q", bytesView.String(), "bytes-value")
	}

	var binAsStr string
	if err := g.Get(t.Context(), "bin", StringSink(&binAsStr)); err != nil {
		t.Fatalf("cached Get(bin) into StringSink failed: %v", err)
	}
	if binAsStr != "bytes-value" || calls.Load() != 2 {
		t.Fatalf("cached Get(bin) = %q (calls=%d), want %q (calls=2)", binAsStr, calls.Load(), "bytes-value")
	}
}

func TestGroupDestPopulatedWritesSinkOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		release := make(chan struct{})

		g := &Group{
			name:       t.Name(),
			cacheBytes: 1024,
			getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
				calls.Add(1)
				if key == "coalesced" {
					<-release
				}
				return dest.SetString("val:" + key)
			}),
		}

		var single string
		singleSink := &countingSink{inner: StringSink(&single)}
		if err := g.Get(t.Context(), "solo", singleSink); err != nil {
			t.Fatalf("single Get failed: %v", err)
		}
		if single != "val:solo" || singleSink.writes.Load() != 1 {
			t.Fatalf("single miss got (%q, writes=%d), want (%q, writes=1)", single, singleSink.writes.Load(), "val:solo")
		}

		const callers = 16
		values := make([]string, callers)
		sinks := make([]*countingSink, callers)
		var wg sync.WaitGroup
		for i := range callers {
			sinks[i] = &countingSink{inner: StringSink(&values[i])}
			wg.Go(func() {
				if err := g.Get(t.Context(), "coalesced", sinks[i]); err != nil {
					t.Errorf("caller %d Get error: %v", i, err)
				}
			})
		}

		synctest.Wait()
		close(release)
		wg.Wait()

		if calls.Load() != 2 {
			t.Fatalf("getter calls = %d, want 2", calls.Load())
		}
		for i := range callers {
			if values[i] != "val:coalesced" {
				t.Errorf("caller %d value = %q, want %q", i, values[i], "val:coalesced")
			}
			if w := sinks[i].writes.Load(); w != 1 {
				t.Errorf("caller %d sink writes = %d, want 1", i, w)
			}
		}
	})
}

func TestGroupByteBudgetEvictionAndLRURecency(t *testing.T) {
	var calls atomic.Int32
	g := &Group{
		name:       t.Name(),
		cacheBytes: 10,
		getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
			calls.Add(1)
			return dest.SetString("v" + key)
		}),
	}

	mustGet := func(key, want string) {
		t.Helper()
		var got string
		if err := g.Get(t.Context(), key, StringSink(&got)); err != nil {
			t.Fatalf("Get(%q) failed: %v", key, err)
		}
		if got != want {
			t.Fatalf("Get(%q) = %q, want %q", key, got, want)
		}
	}

	mustGet("k1", "vk1")
	mustGet("k2", "vk2")
	if calls.Load() != 2 {
		t.Fatalf("calls after k1, k2 = %d, want 2", calls.Load())
	}

	mustGet("k1", "vk1")
	if calls.Load() != 2 {
		t.Fatalf("k1 should have hit cache, calls = %d", calls.Load())
	}

	mustGet("k3", "vk3")
	if calls.Load() != 3 {
		t.Fatalf("calls after k3 = %d, want 3", calls.Load())
	}

	mustGet("k1", "vk1")
	mustGet("k3", "vk3")
	if calls.Load() != 3 {
		t.Fatalf("k1 and k3 should remain cached, calls = %d", calls.Load())
	}

	mustGet("k2", "vk2")
	if calls.Load() != 4 {
		t.Fatalf("k2 should have been evicted as LRU, calls = %d, want 4", calls.Load())
	}
}

func TestGroupOversizedItemAndDisabledCache(t *testing.T) {
	t.Run("oversized-item-not-cached", func(t *testing.T) {
		var calls atomic.Int32
		g := &Group{
			name:       t.Name(),
			cacheBytes: 4,
			getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
				calls.Add(1)
				return dest.SetString("oversized-payload")
			}),
		}

		for range 2 {
			var got string
			if err := g.Get(t.Context(), "big", StringSink(&got)); err != nil {
				t.Fatalf("Get(big) failed: %v", err)
			}
			if got != "oversized-payload" {
				t.Fatalf("Get(big) = %q, want %q", got, "oversized-payload")
			}
		}
		if calls.Load() != 2 {
			t.Fatalf("oversized item getter calls = %d, want 2", calls.Load())
		}
	})

	for _, budget := range []int64{0, -1} {
		t.Run(fmt.Sprintf("budget=%d", budget), func(t *testing.T) {
			var calls atomic.Int32
			g := &Group{
				name:       fmt.Sprintf("%s-%d", t.Name(), budget),
				cacheBytes: budget,
				getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
					calls.Add(1)
					return dest.SetString("v")
				}),
			}

			for range 2 {
				var got string
				if err := g.Get(t.Context(), "k", StringSink(&got)); err != nil || got != "v" {
					t.Fatalf("Get(k) = (%q, %v), want (%q, nil)", got, err, "v")
				}
			}
			if calls.Load() != 2 {
				t.Fatalf("budget %d getter calls = %d, want 2", budget, calls.Load())
			}
		})
	}
}

func TestGroupDistributedRoutingToOwner(t *testing.T) {
	groupName := uniqueGroupName(t, "group")
	const clientAddr = "127.0.0.1:19999"

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ownerAddr := lis.Addr().String()
	ownerPool := NewGRPCPool(ownerAddr)
	t.Cleanup(func() { _ = ownerPool.Close() })
	if err := ownerPool.Set(ownerAddr, clientAddr); err != nil {
		_ = lis.Close()
		t.Fatalf("ownerPool.Set: %v", err)
	}

	srv := grpc.NewServer()
	pb.RegisterGroupCacheServer(srv, ownerPool)
	go func() {
		_ = srv.Serve(lis)
	}()
	t.Cleanup(func() {
		srv.Stop()
		_ = lis.Close()
	})

	var ownerCalls, clientCalls atomic.Int32
	ownerGroup := NewGroup(groupName, 1024, GetterFunc(func(ctx context.Context, key string, dest Sink) error {
		ownerCalls.Add(1)
		return dest.SetString("from-owner:" + key)
	}))
	ownerGroup.RegisterPeers(ownerPool)

	clientPool := NewGRPCPool(clientAddr)
	t.Cleanup(func() { _ = clientPool.Close() })
	if err := clientPool.Set(ownerAddr, clientAddr); err != nil {
		t.Fatalf("clientPool.Set: %v", err)
	}
	clientGroup := &Group{
		name:       groupName,
		cacheBytes: 1024,
		getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
			clientCalls.Add(1)
			return dest.SetString("from-client:" + key)
		}),
	}
	clientGroup.RegisterPeers(clientPool)

	key := findRemoteKey(t, clientPool)

	for attempt := range 2 {
		var got string
		if err := clientGroup.Get(t.Context(), key, StringSink(&got)); err != nil {
			t.Fatalf("attempt %d: Get(%q) failed: %v", attempt, key, err)
		}
		if want := "from-owner:" + key; got != want {
			t.Fatalf("attempt %d: Get(%q) = %q, want %q", attempt, key, got, want)
		}
	}

	if ownerCalls.Load() != 1 {
		t.Fatalf("owner getter calls = %d, want 1", ownerCalls.Load())
	}
	if clientCalls.Load() != 0 {
		t.Fatalf("non-owner getter calls = %d, want 0", clientCalls.Load())
	}
}

func TestGroupDistributedFallbackOnPeerFailure(t *testing.T) {
	const clientAddr = "127.0.0.1:19999"

	var remoteCalls, localCalls atomic.Int32
	failingAddr := startTestGRPCServer(t, &stubGRPCServer{
		get: func(ctx context.Context, req *pb.GetRequest) (*pb.GetResponse, error) {
			remoteCalls.Add(1)
			return nil, status.Error(codes.Internal, "peer down")
		},
	})

	clientPool := NewGRPCPool(clientAddr)
	t.Cleanup(func() { _ = clientPool.Close() })
	if err := clientPool.Set(failingAddr, clientAddr); err != nil {
		t.Fatalf("clientPool.Set: %v", err)
	}

	clientGroup := &Group{
		name:       t.Name(),
		cacheBytes: 1024,
		getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
			localCalls.Add(1)
			return dest.SetString("from-local:" + key)
		}),
	}
	clientGroup.RegisterPeers(clientPool)

	key := findRemoteKey(t, clientPool)

	for attempt := range 2 {
		var got string
		if err := clientGroup.Get(t.Context(), key, StringSink(&got)); err != nil {
			t.Fatalf("attempt %d: Get(%q) failed: %v", attempt, key, err)
		}
		if want := "from-local:" + key; got != want {
			t.Fatalf("attempt %d: Get(%q) = %q, want %q", attempt, key, got, want)
		}
	}

	if remoteCalls.Load() != 1 {
		t.Fatalf("remote peer calls = %d, want 1", remoteCalls.Load())
	}
	if localCalls.Load() != 1 {
		t.Fatalf("local getter calls = %d, want 1", localCalls.Load())
	}
}

func TestGroupDistributedCanceledContextSkipsFallback(t *testing.T) {
	const clientAddr = "127.0.0.1:19999"

	started := make(chan struct{})
	var closeOnce sync.Once
	slowAddr := startTestGRPCServer(t, &stubGRPCServer{
		get: func(ctx context.Context, req *pb.GetRequest) (*pb.GetResponse, error) {
			closeOnce.Do(func() { close(started) })
			<-ctx.Done()
			return nil, status.FromContextError(ctx.Err()).Err()
		},
	})

	clientPool := NewGRPCPool(clientAddr)
	t.Cleanup(func() { _ = clientPool.Close() })
	if err := clientPool.Set(slowAddr, clientAddr); err != nil {
		t.Fatalf("clientPool.Set: %v", err)
	}

	var localCalls atomic.Int32
	clientGroup := &Group{
		name:       t.Name(),
		cacheBytes: 1024,
		getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
			localCalls.Add(1)
			return dest.SetString("unexpected-fallback")
		}),
	}
	clientGroup.RegisterPeers(clientPool)

	key := findRemoteKey(t, clientPool)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
		}
	}()

	var got string
	err := clientGroup.Get(ctx, key, StringSink(&got))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Get with canceled context returned %v, want context.Canceled", err)
	}
	if localCalls.Load() != 0 {
		t.Fatalf("local getter called %d times after context cancellation, want 0", localCalls.Load())
	}
}

func TestGroupRegisterPeersContractsAndConcurrency(t *testing.T) {
	g := &Group{
		name:       t.Name(),
		cacheBytes: 1024,
		getter: GetterFunc(func(ctx context.Context, key string, dest Sink) error {
			return dest.SetString("v:" + key)
		}),
	}

	assertPanics(t, "RegisterPeers(nil)", func() {
		g.RegisterPeers(nil)
	})

	pool := NewGRPCPool("127.0.0.1:19998")
	t.Cleanup(func() { _ = pool.Close() })
	if err := pool.Set("127.0.0.1:19998"); err != nil {
		t.Fatalf("pool.Set: %v", err)
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		g.RegisterPeers(pool)
	})
	for i := range 32 {
		wg.Go(func() {
			key := fmt.Sprintf("k-%d", i)
			var got string
			if err := g.Get(t.Context(), key, StringSink(&got)); err != nil {
				t.Errorf("concurrent Get(%q) failed: %v", key, err)
			}
			if want := "v:" + key; got != want {
				t.Errorf("concurrent Get(%q) = %q, want %q", key, got, want)
			}
		})
	}
	wg.Wait()

	assertPanics(t, "second RegisterPeers call", func() {
		g.RegisterPeers(pool)
	})
}
