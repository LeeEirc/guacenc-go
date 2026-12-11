// Package renderer renders Guacamole recordings through the upstream native
// parser and compositor. The C libraries are linked at build time.
package renderer

/*
#cgo CFLAGS: -I${SRCDIR}/../../libguacenc/include
#cgo LDFLAGS: -lguacenc -lcairo -lpixman-1 -lpng -ljpeg -lwebp -lz -lm -lpthread
#include "bridge.h"
*/
import "C"

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"runtime"
	"runtime/cgo"
	"strings"
	"unsafe"
)

// Options selects native presentation and locking behavior.
type Options struct {
	// AllSyncs includes unchanged presentations. The default includes changed
	// presentations and an ending frame preserving the final timestamp.
	AllSyncs bool
	// Force bypasses the recording's advisory read lock.
	Force bool
	// SkipDamagedImages lets playback continue past incomplete image streams.
	SkipDamagedImages bool
}

type Stats struct {
	Frames         uint64 `json:"frames"`
	BytesRead      uint64 `json:"bytes_read"`
	FirstTimestamp int64  `json:"first_timestamp"`
	LastTimestamp  int64  `json:"last_timestamp"`
}

type renderState struct {
	borrowed   bool
	ctx        context.Context
	callback   func(Frame) error
	err        error
	panicValue any
	panicked   bool
}

// Render calls callback synchronously for each presented frame. Each Frame
// owns its pixels and may be kept after the callback returns. A callback error
// cancels rendering and is returned intact; a panic is re-raised after native
// cleanup. Do not call Render recursively from a callback, or wait there for a
// concurrent Render: the upstream compositor serializes rendering sessions.
// Gzip input is detected by its magic bytes and expanded to a temporary file.
func Render(ctx context.Context, path string, opts Options, callback func(Frame) error) (Stats, error) {
	return renderInput(ctx, path, opts, callback, false)
}

// RenderBorrowed exposes native pixels only until the callback returns. A
// consumer retaining a frame must copy it before returning from the callback.
func RenderBorrowed(ctx context.Context, path string, opts Options, callback func(Frame) error) (Stats, error) {
	return renderInput(ctx, path, opts, callback, true)
}

func renderInput(ctx context.Context, path string, opts Options, callback func(Frame) error, borrowed bool) (Stats, error) {
	rawPath, cleanup, err := PrepareInput(ctx, path, opts)
	if err != nil {
		return Stats{}, err
	}
	defer cleanup()
	return render(ctx, rawPath, opts, callback, borrowed, nil, 0)
}

func render(ctx context.Context, path string, opts Options, callback func(Frame) error, borrowed bool, cache *C.guacenc_seek_cache, targetMS int64) (Stats, error) {
	if callback == nil {
		return Stats{}, errors.New("frame callback is required")
	}
	state := &renderState{ctx: ctx, callback: callback, borrowed: borrowed}
	handle := cgo.NewHandle(state)
	defer handle.Delete()
	stats, err := withInput(ctx, path, opts, func(cpath *C.char, control *C.guacenc_render_control, out *C.guacenc_render_stats, message *C.char, size C.size_t) C.int {
		if cache != nil {
			C.guacenc_render_control_seek(control, cache, C.int64_t(targetMS))
		}
		return C.guacenc_go_render(cpath, C.uintptr_t(handle), boolean(!opts.AllSyncs), boolean(opts.Force), control, out, message, size)
	})
	if state.panicked {
		panic(state.panicValue)
	}
	if state.err != nil {
		return stats, state.err
	}
	return stats, err
}

// Inspect scans the instruction stream without decoding images or drawing.
// Frames counts nondecreasing sync/timestamped mouse presentations, including
// presentations before a drawable screen exists. The timestamps are useful
// for a playback progress bar; Render determines actual drawable frames.
// Inspect checks protocol framing, not every instruction's semantic validity.
func Inspect(ctx context.Context, path string, opts Options) (Stats, error) {
	rawPath, cleanup, err := PrepareInput(ctx, path, opts)
	if err != nil {
		return Stats{}, err
	}
	defer cleanup()
	return inspect(ctx, rawPath, opts)
}

func inspect(ctx context.Context, path string, opts Options) (Stats, error) {
	return withInput(ctx, path, opts, func(cpath *C.char, control *C.guacenc_render_control, out *C.guacenc_render_stats, message *C.char, size C.size_t) C.int {
		return C.guacenc_inspect_file(cpath, boolean(opts.Force), control, out, message, size)
	})
}

func UpstreamVersion() string {
	return C.GoString(C.guacenc_renderer_upstream_version())
}

//export guacencGoFrame
func guacencGoFrame(handle C.uintptr_t, raw *C.guacenc_frame) (result C.int) {
	state := cgo.Handle(handle).Value().(*renderState)
	defer func() {
		if value := recover(); value != nil {
			state.panicValue = value
			state.panicked = true
			result = 1
		}
	}()
	if err := state.ctx.Err(); err != nil {
		state.err = err
		return 1
	}
	const maxInt = int(^uint(0) >> 1)
	if raw == nil || raw.data == nil || raw.pixel_format != C.GUACENC_PIXEL_ARGB32 || uint64(raw.size) > uint64(maxInt) {
		state.err = errors.New("native renderer returned an invalid frame")
		return 1
	}
	frame := Frame{
		Width: int(raw.width), Height: int(raw.height), Stride: int(raw.stride),
		Timestamp: int64(raw.timestamp), InputOffset: uint64(raw.input_offset),
		Data: unsafe.Slice((*byte)(unsafe.Pointer(raw.data)), int(raw.size)),
	}
	if err := frame.Validate(); err != nil {
		state.err = fmt.Errorf("native renderer: %w", err)
		return 1
	}
	if !state.borrowed {
		frame.Data = append([]byte(nil), frame.Data...)
	}
	if err := state.callback(frame); err != nil {
		state.err = err
		return 1
	}
	return 0
}

func boolean(value bool) C.int {
	if value {
		return 1
	}
	return 0
}

func withInput(ctx context.Context, path string, opts Options, run func(*C.char, *C.guacenc_render_control, *C.guacenc_render_stats, *C.char, C.size_t) C.int) (Stats, error) {
	if err := ctx.Err(); err != nil {
		return Stats{}, err
	}
	if strings.IndexByte(path, 0) >= 0 {
		return Stats{}, errors.New("recording path contains a NUL byte")
	}
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	control := C.guacenc_render_control_alloc()
	if control == nil {
		return Stats{}, errors.New("cannot allocate render cancellation control")
	}
	defer C.guacenc_render_control_free(control)
	if opts.SkipDamagedImages {
		C.guacenc_render_control_skip_damaged_images(control)
	}
	stop := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		select {
		case <-ctx.Done():
			C.guacenc_render_control_cancel(control)
		case <-stop:
		}
	}()
	defer func() { close(stop); <-stopped }()
	// The native reentrancy guard is thread-local. Pin this goroutine for the
	// native call and any callbacks into Go, including recursive calls.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var out C.guacenc_render_stats
	var message [1024]C.char
	result := run(cpath, control, &out, &message[0], C.size_t(len(message)))
	stats := Stats{
		Frames: uint64(out.frames), BytesRead: uint64(out.bytes_read),
		FirstTimestamp: int64(out.first_timestamp), LastTimestamp: int64(out.last_timestamp),
	}
	if err := ctx.Err(); err != nil {
		return stats, err
	}
	if result != 0 {
		return stats, fmt.Errorf("render %q: %s", path, C.GoString(&message[0]))
	}
	return stats, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// PrepareInput expands a gzip recording once for a playback session. The
// caller releases the backing file after all seeks and inspection have ended.
func PrepareInput(ctx context.Context, path string, opts Options) (string, func(), error) {
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	source, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer source.Close()
	info, err := source.Stat()
	if err != nil {
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, errors.New("recording must be a regular file")
	}
	var magic [2]byte
	n, err := io.ReadFull(source, magic[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", nil, err
	}
	if n != 2 || magic != [2]byte{0x1f, 0x8b} {
		return path, func() {}, nil
	}
	if _, err := source.Seek(0, io.SeekStart); err != nil {
		return "", nil, err
	}
	compressed, err := gzip.NewReader(contextReader{ctx, source})
	if err != nil {
		return "", nil, fmt.Errorf("read gzip recording: %w", err)
	}
	defer compressed.Close()
	temporary, err := os.CreateTemp("", "guacenc-recording-*")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.Remove(temporary.Name()) }
	written, copyErr := io.CopyBuffer(temporary, contextReader{ctx, compressed}, make([]byte, 1024*1024))
	// A recording interrupted during compression may still contain complete
	// presentations. Let the playback parser inspect that prefix.
	if opts.SkipDamagedImages && written > 0 && errors.Is(copyErr, io.ErrUnexpectedEOF) {
		copyErr = nil
	}
	closeErr := temporary.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("expand gzip recording: %w", err)
	}
	return temporary.Name(), cleanup, nil
}

// DisplayImage copies Cairo pixels straight into the premultiplied RGBA layout
// used by the desktop. Channel conversion and the ownership copy share a pass.
func (f Frame) DisplayImage(dest *image.RGBA) *image.RGBA {
	if f.Validate() != nil {
		return nil
	}
	bounds := image.Rect(0, 0, f.Width, f.Height)
	if dest == nil || dest.Rect != bounds || dest.Stride != f.Width*4 || len(dest.Pix) != f.Width*4*f.Height {
		dest = image.NewRGBA(bounds)
	}
	C.guacenc_display_rgba((*C.uint8_t)(unsafe.Pointer(&dest.Pix[0])), (*C.uint8_t)(unsafe.Pointer(&f.Data[0])), C.int(f.Width), C.int(f.Height), C.int(f.Stride))
	return dest
}
