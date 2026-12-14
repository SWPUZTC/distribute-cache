package singleflight

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
)

func TestDo(t *testing.T) {
	var g Group
	v, err := g.Do("key", func() (any, error) {
		return "bar", nil
	})
	if got, want := fmt.Sprintf("%v (%T)", v, v), "bar (string)"; got != want {
		t.Errorf("Do = %v; want %v", got, want)
	}
	if err != nil {
		t.Errorf("Do error = %v", err)
	}
}

func TestDoErr(t *testing.T) {
	var g Group
	someErr := errors.New("some error")
	v, err := g.Do("key", func() (any, error) {
		return nil, someErr
	})
	if err != someErr {
		t.Errorf("Do error = %v; want someErr", err)
	}
	if v != nil {
		t.Errorf("unexpected non-nil value %#v", v)
	}
}

func TestDoDupSuppress(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g Group
		c := make(chan string)
		var calls atomic.Int32
		fn := func() (any, error) {
			calls.Add(1)
			return <-c, nil
		}

		const n = 10
		var wg sync.WaitGroup
		for range n {
			wg.Go(func() {
				v, err := g.Do("key", fn)
				if err != nil {
					t.Errorf("Do error: %v", err)
				}
				if v.(string) != "bar" {
					t.Errorf("got %q; want %q", v, "bar")
				}
			})
		}
		synctest.Wait()
		c <- "bar"
		wg.Wait()
		if got := calls.Load(); got != 1 {
			t.Errorf("number of calls = %d; want 1", got)
		}
	})
}

func TestDoPanicUnblocksWaitersAndCleansUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var g Group
		started := make(chan struct{})
		release := make(chan struct{})
		const panicMsg = "boom"

		const callers = 8
		panics := make([]any, callers)
		var wg sync.WaitGroup
		for i := range callers {
			wg.Go(func() {
				defer func() {
					panics[i] = recover()
				}()
				_, _ = g.Do("panic-key", func() (any, error) {
					close(started)
					<-release
					panic(panicMsg)
				})
			})
		}

		<-started
		synctest.Wait()
		close(release)
		wg.Wait()

		for i, p := range panics {
			if p != panicMsg {
				t.Errorf("caller %d recovered %v, want %q", i, p, panicMsg)
			}
		}

		got, err := g.Do("panic-key", func() (any, error) {
			return "recovered", nil
		})
		if err != nil {
			t.Fatalf("subsequent Do error = %v", err)
		}
		if got != "recovered" {
			t.Fatalf("subsequent Do = %v, want %q", got, "recovered")
		}
	})
}
