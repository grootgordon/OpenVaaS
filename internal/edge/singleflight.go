package edge

import (
	"context"
	"fmt"
	"os"
	"sync"
)

// loadResult is what a cache fill produces. When temp is set the body
// lives in an unlisted temporary file (purged while in flight) instead of
// the cache.
type loadResult struct {
	meta   cacheMeta
	status string
	temp   string
}

type flightCall struct {
	done chan struct{}
	res  *loadResult
	err  error
	refs int
}

// flightGroup collapses concurrent work for the same key: the first
// caller runs fn, the others wait for its result.
type flightGroup struct {
	mu    sync.Mutex
	calls map[string]*flightCall
}

func newFlightGroup() *flightGroup {
	return &flightGroup{calls: map[string]*flightCall{}}
}

// do runs fn for key unless another caller is already doing so, and waits
// for that call. Every caller must invoke the returned release exactly
// once, when it is done with the result: the last release removes a
// temporary body. release is nil only when err is not nil and the caller
// never joined.
func (g *flightGroup) do(ctx context.Context, key string, fn func() (*loadResult, error)) (res *loadResult, release func(), err error) {
	g.mu.Lock()
	c, ok := g.calls[key]
	if !ok {
		c = &flightCall{done: make(chan struct{})}
		g.calls[key] = c
	}
	c.refs++
	g.mu.Unlock()

	release = func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		c.refs--
		if c.refs == 0 {
			delete(g.calls, key)
			if c.res != nil && c.res.temp != "" {
				_ = os.Remove(c.res.temp)
			}
		}
	}

	if !ok {
		func() {
			defer close(c.done)
			defer func() {
				if rec := recover(); rec != nil {
					c.err = fmt.Errorf("edge: origin fetch panicked: %v", rec)
				}
			}()
			c.res, c.err = fn()
		}()
		return c.res, release, c.err
	}
	select {
	case <-c.done:
		if c.err == nil && c.res == nil {
			return nil, release, fmt.Errorf("edge: origin fetch produced no result")
		}
		return c.res, release, c.err
	case <-ctx.Done():
		return nil, release, ctx.Err()
	}
}
