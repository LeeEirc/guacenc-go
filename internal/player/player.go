// Package player plays native recordings using a bounded in-memory frame buffer.
package player

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"math"
	"sync"
	"time"

	"github.com/LeeEirc/guacenc-go/internal/renderer"
)

type State struct {
	Position float64 `json:"position"`
	Duration float64 `json:"duration"`
	Playing  bool    `json:"playing"`
	Loading  bool    `json:"loading"`
	Speed    float64 `json:"speed"`
	Sequence uint64  `json:"sequence"`
	Width    int     `json:"width"`
	Height   int     `json:"height"`
	Error    string  `json:"error,omitempty"`
}

type Player struct {
	mu             sync.Mutex
	ctx            context.Context
	cancel         context.CancelFunc
	renderCancel   context.CancelFunc
	wg             sync.WaitGroup
	source         *renderer.Playback
	generation     uint64
	wake           chan struct{}
	base           float64
	since          time.Time
	state          State
	png            []byte
	raw            bool
	frame          *image.RGBA
	spare          *image.RGBA
	changed        chan struct{}
	closed         bool
	firstTimestamp int64
	haveFirst      bool
	lastTimestamp  int64
	haveLast       bool
}

func New(ctx context.Context, path string, force bool) *Player {
	return newPlayer(ctx, path, force, false)
}

// NewNative publishes premultiplied RGBA frames to the desktop transport.
func NewNative(ctx context.Context, path string) *Player {
	return newPlayer(ctx, path, false, true)
}

func newPlayer(ctx context.Context, path string, force, raw bool) *Player {
	ctx, cancel := context.WithCancel(ctx)
	p := &Player{
		ctx: ctx, cancel: cancel, raw: raw,
		source:  renderer.NewPlayback(ctx, path, renderer.Options{Force: force, SkipDamagedImages: true}),
		changed: make(chan struct{}, 1), wake: make(chan struct{}),
		state: State{Speed: 1, Playing: true, Duration: -1},
	}
	p.mu.Lock()
	p.startLocked(0)
	p.wg.Add(1)
	p.mu.Unlock()
	go func() {
		defer p.wg.Done()
		stats, err := p.source.Inspect(ctx)
		if err != nil {
			return
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.lastTimestamp = stats.LastTimestamp
		p.haveLast = true
		p.notifyLocked()
		if p.haveFirst {
			p.state.Duration = math.Max(0, float64(p.lastTimestamp-p.firstTimestamp)/1000)
		}
	}()
	return p
}

func (p *Player) notifyLocked() {
	select {
	case p.changed <- struct{}{}:
	default:
	}
}
func (p *Player) signalLocked() { close(p.wake); p.wake = make(chan struct{}); p.notifyLocked() }

// TakeSnapshot transfers the latest display frame to the pipe writer. Passing
// back its last written frame allows the next render to reuse that allocation.
func (p *Player) TakeSnapshot(released *image.RGBA) (State, *image.RGBA) {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.state
	s.Position = p.positionLocked()
	frame := p.frame
	p.frame = nil
	if released != nil {
		p.spare = released
	}
	return s, frame
}
func (p *Player) Changes() <-chan struct{} { return p.changed }
func (p *Player) positionLocked() float64 {
	pos := p.base
	if p.state.Playing && !p.state.Loading {
		pos += time.Since(p.since).Seconds() * p.state.Speed
	}
	if p.state.Duration >= 0 && pos > p.state.Duration {
		pos = p.state.Duration
	}
	return pos
}
func (p *Player) State() State {
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.state
	s.Position = p.positionLocked()
	return s
}
func (p *Player) Image() []byte { p.mu.Lock(); defer p.mu.Unlock(); return p.png }

func (p *Player) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.base = p.positionLocked()
	p.state.Playing = false
	p.signalLocked()
}
func (p *Player) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.state.Playing {
		return
	}
	if p.state.Duration >= 0 && p.base >= p.state.Duration {
		p.startLocked(0)
	}
	p.since = time.Now()
	p.state.Playing = true
	p.signalLocked()
}
func (p *Player) SetSpeed(speed float64) error {
	if math.IsNaN(speed) || math.IsInf(speed, 0) || speed < 0.1 || speed > 16 {
		return errors.New("speed must be between 0.1 and 16")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.base = p.positionLocked()
	p.since = time.Now()
	p.state.Speed = speed
	p.signalLocked()
	return nil
}
func (p *Player) Seek(seconds float64) error {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		return errors.New("seek position must be a nonnegative number")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return errors.New("player closed")
	}
	if p.state.Duration >= 0 && seconds > p.state.Duration {
		seconds = p.state.Duration
	}
	p.startLocked(seconds)
	return nil
}
func (p *Player) Close() {
	p.mu.Lock()
	p.closed = true
	p.cancel()
	p.signalLocked()
	p.mu.Unlock()
	p.wg.Wait()
	p.source.Close()
}

func (p *Player) startLocked(target float64) {
	if p.renderCancel != nil {
		p.renderCancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.renderCancel = cancel
	p.generation++
	generation := p.generation
	p.base = target
	p.since = time.Now()
	p.state.Loading = true
	p.state.Error = ""
	p.signalLocked()
	p.wg.Add(1)
	go func() { defer p.wg.Done(); p.render(ctx, generation, target) }()
}
func (p *Player) ready(generation uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation == generation {
		p.state.Loading = false
		p.since = time.Now()
		p.signalLocked()
	}
}
func (p *Player) publish(generation uint64, f renderer.Frame) error {
	var b bytes.Buffer
	var img *image.RGBA
	if p.raw {
		p.mu.Lock()
		spare := p.spare
		p.spare = nil
		p.mu.Unlock()
		img = f.DisplayImage(spare)
	} else {
		encoder := png.Encoder{CompressionLevel: png.BestSpeed}
		if err := encoder.Encode(&b, f.RGBA()); err != nil {
			return err
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation != generation {
		return context.Canceled
	}
	if p.raw {
		if p.frame != nil {
			p.spare = p.frame
		}
		p.frame = img
	} else {
		p.png = b.Bytes()
	}
	p.notifyLocked()
	p.state.Width = f.Width
	p.state.Height = f.Height
	p.state.Sequence++
	return nil
}
func (p *Player) wait(ctx context.Context, generation uint64, position float64) error {
	for {
		p.mu.Lock()
		if p.generation != generation {
			p.mu.Unlock()
			return context.Canceled
		}
		wake := p.wake
		playing := p.state.Playing
		delta := (position - p.positionLocked()) / p.state.Speed
		p.mu.Unlock()
		if err := ctx.Err(); err != nil {
			return err
		}
		if delta <= 0 {
			return nil
		}
		if !playing {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-wake:
			}
			continue
		}
		delay := time.Duration(math.Min(delta, 3600) * float64(time.Second))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}
func (p *Player) render(ctx context.Context, generation uint64, target float64) {
	var first int64
	var previous *renderer.Frame
	started := false
	seen := false
	targetMS := int64(math.MaxInt64)
	if target*1000 < math.MaxInt64 {
		targetMS = int64(target * 1000)
		// Multiplication can round a position just before a frame up to
		// its exact millisecond. Keep the prior presentation available.
		if float64(targetMS)/1000 > target {
			targetMS--
		}
	}
	stats, err := p.source.RenderFrom(ctx, targetMS, func(f renderer.Frame, origin int64) error {
		if !seen {
			first = origin
			seen = true
			p.mu.Lock()
			if generation == p.generation {
				p.firstTimestamp = first
				p.haveFirst = true
				if p.haveLast {
					p.state.Duration = math.Max(0, float64(p.lastTimestamp-first)/1000)
				}
			}
			p.mu.Unlock()
		}
		position := float64(f.Timestamp-first) / 1000
		if !started {
			if position < target {
				var storage []byte
				if previous != nil {
					storage = previous.Data[:0]
				}
				owned := f
				owned.Data = append(storage, f.Data...)
				previous = &owned
				return nil
			}
			p.ready(generation)
			started = true
			if previous != nil && position > target {
				if err := p.publish(generation, *previous); err != nil {
					return err
				}
			}
			previous = nil
			if position == target {
				return p.publish(generation, f)
			}
		}
		if err := p.wait(ctx, generation, position); err != nil {
			return err
		}
		// Reconstruct every drawing instruction, but skip encoding presentations
		// already overtaken by the playback clock. The ending frame is retained
		// because the clock is capped at the discovered recording duration.
		p.mu.Lock()
		late := p.state.Playing && p.positionLocked()-position > 0.1 && p.state.Duration >= 0
		p.mu.Unlock()
		if late {
			return nil
		}
		return p.publish(generation, f)
	})
	if ctx.Err() != nil {
		return
	}
	if err == nil && !started && previous != nil {
		p.ready(generation)
		err = p.publish(generation, *previous)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.generation != generation {
		return
	}
	p.state.Loading = false
	p.state.Playing = false
	if err != nil {
		p.state.Error = err.Error()
	} else if !seen {
		p.state.Error = "recording contains no renderable frames"
	} else {
		p.state.Duration = float64(stats.LastTimestamp-first) / 1000
		p.base = p.state.Duration
	}
	p.signalLocked()
}
