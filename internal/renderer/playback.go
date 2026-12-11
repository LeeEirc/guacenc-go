package renderer

/*
#include "bridge.h"
*/
import "C"

import (
	"context"
	"errors"
	"sync"
)

// Playback owns the seek history and expanded input of a single player. Input
// inspection may run alongside rendering. Close after both have returned.
type Playback struct {
	opts    Options
	prepare func() (string, error)
	cleanup func()
	close   sync.Once
	cache   *C.guacenc_seek_cache
}

func NewPlayback(ctx context.Context, path string, opts Options) *Playback {
	p := &Playback{opts: opts, cache: C.guacenc_seek_cache_alloc()}
	p.prepare = sync.OnceValues(func() (string, error) {
		raw, cleanup, err := PrepareInput(ctx, path, opts)
		p.cleanup = cleanup
		return raw, err
	})
	return p
}

func (p *Playback) Inspect(ctx context.Context) (Stats, error) {
	path, err := p.prepare()
	if err != nil {
		return Stats{}, err
	}
	return inspect(ctx, path, p.opts)
}

// RenderFrom presents borrowed frames around targetMS and then continues
// sequentially. Every callback receives the original drawable time origin.
func (p *Playback) RenderFrom(ctx context.Context, targetMS int64, callback func(Frame, int64) error) (Stats, error) {
	path, err := p.prepare()
	if err != nil {
		return Stats{}, err
	}
	if p.cache == nil {
		return Stats{}, errors.New("cannot allocate playback seek cache")
	}
	origin := int64(-1)
	return render(ctx, path, p.opts, func(f Frame) error {
		if origin < 0 {
			origin = int64(C.guacenc_seek_cache_origin(p.cache))
		}
		return callback(f, origin)
	}, true, p.cache, targetMS)
}

func (p *Playback) Close() {
	p.close.Do(func() {
		C.guacenc_seek_cache_free(p.cache)
		if p.cleanup != nil {
			p.cleanup()
		}
	})
}
