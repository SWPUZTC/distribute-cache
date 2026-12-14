package geecache

import "testing"

func TestCacheZeroValue(t *testing.T) {
	var c cache

	if got := c.items(); got != 0 {
		t.Errorf("zero cache items() = %d, want 0", got)
	}
	if got := c.bytes(); got != 0 {
		t.Errorf("zero cache bytes() = %d, want 0", got)
	}
	if v, ok := c.get("missing"); ok || v.Len() != 0 {
		t.Errorf("zero cache get(missing) = (%q, %t), want (empty, false)", v.String(), ok)
	}

	c.removeOldest()
	if c.items() != 0 || c.bytes() != 0 {
		t.Errorf("after removeOldest on zero cache got items=%d bytes=%d, want 0, 0", c.items(), c.bytes())
	}
}

func TestCacheAddAndRemoveOldestTrackAccounting(t *testing.T) {
	var c cache

	c.add("k1", ByteView{s: "abc"})
	if c.items() != 1 || c.bytes() != 5 {
		t.Fatalf("after adding k1: items=%d bytes=%d, want 1, 5", c.items(), c.bytes())
	}

	c.add("k2", ByteView{b: []byte("1234")})
	if c.items() != 2 || c.bytes() != 11 {
		t.Fatalf("after adding k2: items=%d bytes=%d, want 2, 11", c.items(), c.bytes())
	}

	v, ok := c.get("k1")
	if !ok || v.String() != "abc" {
		t.Fatalf("get(k1) = (%q, %t), want (%q, true)", v.String(), ok, "abc")
	}

	c.removeOldest()
	if c.items() != 1 || c.bytes() != 5 {
		t.Fatalf("after evicting k2: items=%d bytes=%d, want 1, 5", c.items(), c.bytes())
	}
	if _, ok := c.get("k2"); ok {
		t.Fatal("k2 should have been evicted as least recently used")
	}

	c.removeOldest()
	if c.items() != 0 || c.bytes() != 0 {
		t.Fatalf("after evicting k1: items=%d bytes=%d, want 0, 0", c.items(), c.bytes())
	}
	if _, ok := c.get("k1"); ok {
		t.Fatal("k1 should have been evicted")
	}

	c.removeOldest()
	if c.items() != 0 || c.bytes() != 0 {
		t.Fatalf("after extra removeOldest: items=%d bytes=%d, want 0, 0", c.items(), c.bytes())
	}
}

func TestCacheOverwriteUpdatesBytesWithoutDrift(t *testing.T) {
	var c cache

	c.add("key", ByteView{s: "short"})
	if c.items() != 1 || c.bytes() != int64(len("key")+len("short")) {
		t.Fatalf("initial add: items=%d bytes=%d, want 1, %d", c.items(), c.bytes(), len("key")+len("short"))
	}

	c.add("key", ByteView{s: "much-longer-value"})
	wantLong := int64(len("key") + len("much-longer-value"))
	if c.items() != 1 || c.bytes() != wantLong {
		t.Fatalf("longer overwrite: items=%d bytes=%d, want 1, %d", c.items(), c.bytes(), wantLong)
	}
	if v, ok := c.get("key"); !ok || v.String() != "much-longer-value" {
		t.Fatalf("get after overwrite = (%q, %t), want (%q, true)", v.String(), ok, "much-longer-value")
	}

	c.add("key", ByteView{s: "s"})
	wantShort := int64(len("key") + 1)
	if c.items() != 1 || c.bytes() != wantShort {
		t.Fatalf("shorter overwrite: items=%d bytes=%d, want 1, %d", c.items(), c.bytes(), wantShort)
	}

	c.removeOldest()
	if c.items() != 0 || c.bytes() != 0 {
		t.Fatalf("after evicting overwritten key: items=%d bytes=%d, want 0, 0", c.items(), c.bytes())
	}
}
