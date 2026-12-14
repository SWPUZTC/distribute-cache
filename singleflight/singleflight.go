package singleflight

import "sync"

type call struct {
	wg       sync.WaitGroup
	val      any
	err      error
	panicked bool
	panicVal any
}

type Group struct {
	mu sync.Mutex
	m  map[string]*call
}

func (g *Group) Do(key string, fn func() (any, error)) (any, error) {
	g.mu.Lock()
	if g.m == nil {
		g.m = make(map[string]*call)
	}
	if c, ok := g.m[key]; ok {
		g.mu.Unlock()
		c.wg.Wait()
		if c.panicked {
			panic(c.panicVal)
		}
		return c.val, c.err
	}
	c := new(call)
	c.wg.Add(1)
	g.m[key] = c
	g.mu.Unlock()

	func() {
		normalReturn := false
		defer func() {
			if !normalReturn {
				c.panicked = true
				c.panicVal = recover()
			}
			g.mu.Lock()
			delete(g.m, key)
			g.mu.Unlock()
			c.wg.Done()
		}()
		c.val, c.err = fn()
		normalReturn = true
	}()

	if c.panicked {
		panic(c.panicVal)
	}
	return c.val, c.err
}
