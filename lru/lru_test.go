package lru_test

import (
	"context"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"time"

	"geecache/lru"
)

func checkGet(t *testing.T, c *lru.Cache, key string, want any, wantOK bool) {
	t.Helper()
	got, ok := c.Get(key)
	if !reflect.DeepEqual(got, want) || ok != wantOK {
		t.Errorf("Get(%q) = (%#v, %t), want (%#v, %t)", key, got, ok, want, wantOK)
	}
}

func checkLen(t *testing.T, c *lru.Cache, want int) {
	t.Helper()
	if got := c.Len(); got != want {
		t.Errorf("Len() = %d, want %d", got, want)
	}
}

func TestAddEvictsLeastRecentlyUsed(t *testing.T) {
	c := lru.New(1)
	c.Add("old", "first")
	c.Add("new", "second")

	checkLen(t, c, 1)
	checkGet(t, c, "old", nil, false)
	checkGet(t, c, "new", "second", true)
}

func TestGetRefreshesRecency(t *testing.T) {
	c := lru.New(2)
	c.Add("a", "1")
	c.Add("乙", "2")
	checkLen(t, c, 2)
	checkGet(t, c, "a", "1", true)
	checkGet(t, c, "missing", nil, false)

	c.Add("c", "3")
	checkGet(t, c, "乙", nil, false)
	checkGet(t, c, "a", "1", true)
	checkGet(t, c, "c", "3", true)
	checkLen(t, c, 2)
}

func TestAddUpdatesValueAndRecency(t *testing.T) {
	c := lru.New(2)
	c.Add("a", "1")
	c.Add("b", "2")
	c.Add("a", "1234")
	checkLen(t, c, 2)

	c.RemoveOldest()
	checkGet(t, c, "b", nil, false)
	checkGet(t, c, "a", "1234", true)
	checkLen(t, c, 1)
}

func TestEvictionsCallCallbackInOrder(t *testing.T) {
	type eviction struct {
		key   any
		value any
	}
	var got []eviction
	c := lru.New(2)
	c.OnEvicted = func(key any, value any) {
		got = append(got, eviction{key, value})
	}
	want := []eviction{{"a", 1}, {"b", 2}, {"c", 3}, {"d", 4}}

	c.RemoveOldest()
	c.Add("a", 1)
	c.Add("b", 2)
	c.Add("c", 3)
	c.Add("d", 4)
	checkLen(t, c, 2)
	if !reflect.DeepEqual(got, want[:2]) {
		t.Errorf("callbacks after Add = %v, want %v", got, want[:2])
	}

	c.RemoveOldest()
	checkGet(t, c, "c", nil, false)
	c.RemoveOldest()
	checkGet(t, c, "d", nil, false)
	c.RemoveOldest()
	checkLen(t, c, 0)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("callbacks after RemoveOldest = %v, want %v", got, want)
	}
}

func TestZeroCapacityIsUnlimited(t *testing.T) {
	c := lru.New(0)
	c.Add("a", "123")
	c.Add("b", "456")
	c.Add("nil", nil)
	checkLen(t, c, 3)
	checkGet(t, c, "a", "123", true)
	checkGet(t, c, "b", "456", true)
	checkGet(t, c, "nil", nil, true)
}

func TestCapacityCountsEntriesNotBytes(t *testing.T) {
	c := lru.New(1)
	c.Add("a", []byte("1234"))
	checkLen(t, c, 1)
	checkGet(t, c, "a", []byte("1234"), true)
}

func TestRemoveFreesEntry(t *testing.T) {
	c := lru.New(1)
	c.Add("a", "1")
	c.Remove("a")
	checkLen(t, c, 0)
	checkGet(t, c, "a", nil, false)

	c.Add("b", "2")
	checkLen(t, c, 1)
	checkGet(t, c, "b", "2", true)
}

func TestNegativeCapacityDoesNotHang(t *testing.T) {
	const childArg = "lru-negative-capacity-child"
	if os.Args[len(os.Args)-1] == childArg {
		// A panic can reject invalid capacity. This test only checks termination.
		defer func() {
			if reason := recover(); reason != nil {
				t.Logf("negative capacity rejected: %v", reason)
			}
		}()
		if c := lru.New(-1); c != nil {
			c.Add("a", "1")
		}
		return
	}

	const limit = 2 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0],
		"-test.run=^"+t.Name()+"$", "-test.timeout="+(2*limit).String(), "--", childArg)
	if output, err := cmd.CombinedOutput(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			t.Fatalf("New(-1) followed by Add did not return within %s", limit)
		}
		t.Fatalf("negative capacity subprocess failed: %v\n%s", err, output)
	}
}
