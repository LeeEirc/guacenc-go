package export

/*
#define CAIRO_WIN32_STATIC_BUILD 1
#include <cairo/cairo.h>

// Surface wrappers borrow both byte slices for this call only. RGB24 is
// Cairo's native-endian 32-bit pixel format with an unused alpha channel.
static cairo_status_t scale_video_frame(unsigned char *src, int sw, int sh, int stride,
        unsigned char *dst, int dw, int dh, int x, int y, int w, int h) {
    cairo_surface_t *source = cairo_image_surface_create_for_data(src, CAIRO_FORMAT_RGB24, sw, sh, stride);
    cairo_surface_t *target = cairo_image_surface_create_for_data(dst, CAIRO_FORMAT_RGB24, dw, dh, dw * 4);
    cairo_t *cr = cairo_create(target);
    cairo_rectangle(cr, x, y, w, h);
    cairo_clip(cr);
    cairo_translate(cr, x, y);
    cairo_scale(cr, (double) w / sw, (double) h / sh);
    cairo_set_source_surface(cr, source, 0, 0);
    cairo_pattern_set_filter(cairo_get_source(cr), CAIRO_FILTER_BILINEAR);
    cairo_pattern_set_extend(cairo_get_source(cr), CAIRO_EXTEND_PAD);
    cairo_set_operator(cr, CAIRO_OPERATOR_SOURCE);
    cairo_paint(cr);
    cairo_surface_flush(target);
    cairo_status_t status = cairo_status(cr);
    cairo_destroy(cr);
    cairo_surface_destroy(target);
    cairo_surface_destroy(source);
    return status;
}
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"github.com/LeeEirc/guacenc-go/internal/childproc"
	"github.com/LeeEirc/guacenc-go/internal/renderer"
)

type VideoOptions struct {
	FPS       int
	Width     int
	Height    int
	FFmpeg    string
	Force     bool
	Overwrite bool
	// Preset selects the libx264 speed/compression tradeoff. Defaults to medium.
	Preset string
	// OnProgress receives encoded time relative to the first drawable frame.
	// Calls are serialized, finish before Video returns, and should return promptly.
	OnProgress func(time.Duration)
}

// CLI archives keep their private encoder beside guacenc. Desktop bundles
// use the regular ffmpeg executable name in their private application folder.
func resolveFFmpeg(override string) (string, error) {
	if override != "" {
		return exec.LookPath(override)
	}
	exe, err := os.Executable()
	if err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		for _, name := range []string{"guacenc-ffmpeg", "ffmpeg"} {
			if runtime.GOOS == "windows" {
				name += ".exe"
			}
			if path, err := exec.LookPath(filepath.Join(filepath.Dir(exe), name)); err == nil {
				return path, nil
			}
		}
	}
	return exec.LookPath("ffmpeg")
}

// Video streams timestamped raw images to FFmpeg, producing constant-rate H.264 MP4.
// The recording's timestamps determine how long every image is held. The
// result's duration is rounded up to a whole frame (a single frame for a
// zero-duration recording). Resolution changes are fitted to a fixed canvas.
func Video(ctx context.Context, path, output string, opts VideoOptions) (stats renderer.Stats, err error) {
	if opts.Preset == "" {
		opts.Preset = "medium"
	}
	switch opts.Preset {
	case "ultrafast", "superfast", "veryfast", "faster", "fast", "medium", "slow", "slower", "veryslow", "placebo":
	default:
		return stats, fmt.Errorf("unsupported libx264 preset %q", opts.Preset)
	}
	if opts.FPS == 0 {
		opts.FPS = 30
	}
	if opts.FPS < 1 || opts.FPS > 240 {
		return stats, errors.New("video fps must be between 1 and 240")
	}
	if (opts.Width == 0) != (opts.Height == 0) || opts.Width < 0 || opts.Height < 0 {
		return stats, errors.New("video width and height must both be positive or both omitted")
	}
	if opts.Width != 0 {
		if _, _, err := canvasSize(opts.Width, opts.Height); err != nil {
			return stats, err
		}
	}
	if err := checkOutput(output, opts.Overwrite); err != nil {
		return stats, err
	}
	if source, sourceErr := os.Stat(path); sourceErr == nil {
		if destination, destinationErr := os.Stat(output); destinationErr == nil && os.SameFile(source, destination) {
			return stats, errors.New("video output must differ from the input recording")
		}
	}
	ffmpeg, err := resolveFFmpeg(opts.FFmpeg)
	if err != nil {
		return stats, fmt.Errorf("video export requires FFmpeg with libx264: %w", err)
	}
	temporary, err := os.CreateTemp(filepath.Dir(output), ".guacenc-video-*.mp4")
	if err != nil {
		return stats, err
	}
	defer os.Remove(temporary.Name())
	if err = temporary.Close(); err != nil {
		return stats, err
	}
	var command *exec.Cmd
	var input io.WriteCloser
	var diagnostics tailLog
	completed := false
	defer func() {
		if command != nil && !completed {
			_ = input.Close()
			_ = command.Process.Kill()
			_ = command.Wait()
			if err != nil && len(diagnostics.data) != 0 {
				err = fmt.Errorf("%w; FFmpeg: %s", err, strings.TrimSpace(string(diagnostics.data)))
			}
		}
		if err != nil && ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	var current renderer.Frame
	var canvas videoCanvas
	stream := matroskaVideo{fps: int64(opts.FPS)}
	progress := videoProgress{report: opts.OnProgress}
	var origin, emitted int64
	width, height := opts.Width, opts.Height
	emitUntil := func(timestamp int64) error {
		if timestamp < origin {
			return errors.New("recording timestamp precedes first frame")
		}
		delta := timestamp - origin
		if delta < 0 || delta > math.MaxInt64/int64(time.Millisecond) {
			return errors.New("recording time range is too large")
		}
		n := delta * int64(opts.FPS)
		frames := n / 1000
		if n%1000 != 0 {
			frames++
		}
		if emitted >= frames {
			return nil
		}
		// Several source updates may fall in a single output interval. Only
		// prepare pixels for the frame actually sampled by the CFR timeline.
		pixels, err := canvas.prepare(current)
		if err != nil {
			return err
		}
		progress.limit.Store(delta * 1000)
		// FFmpeg can queue many frame references before the next input packet.
		// Bound the run even for recordings left on one screen for hours.
		const maxFramesPerPacket = 120
		for emitted < frames {
			if err := ctx.Err(); err != nil {
				return err
			}
			end := min(emitted+maxFramesPerPacket, frames)
			if err := stream.writeSpan(emitted, end, pixels); err != nil {
				return fmt.Errorf("write video pixels: %w", err)
			}
			emitted = end
		}
		return nil
	}
	stats, err = renderer.Render(ctx, path, renderer.Options{Force: opts.Force}, func(frame renderer.Frame) error {
		if command == nil {
			origin = frame.Timestamp
			if width == 0 {
				width, height = frame.Width, frame.Height
			}
			var err error
			width, height, err = canvasSize(width, height)
			if err != nil {
				return err
			}
			canvas.width, canvas.height = width, height
			args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-y"}
			if opts.OnProgress != nil {
				args = append(args, "-stats_period", "0.2", "-progress", "pipe:1")
			}
			// Convert each changed image once, before the fps filter holds it for
			// the frame's declared duration. The fractional CFR clock is rounded
			// back to the nearest integral tick after microsecond transport.
			filter := "format=yuv420p,fps=" + strconv.Itoa(opts.FPS) + ":round=near"
			args = append(args, "-f", "matroska", "-probesize", "32", "-analyzeduration", "1", "-i", "pipe:0", "-an", "-vf", filter,
				"-c:v", "libx264", "-preset", opts.Preset, "-crf", "18",
				"-pix_fmt", "yuv420p", "-movflags", "+faststart", "-f", "mp4", temporary.Name())
			command = exec.CommandContext(ctx, ffmpeg, args...)
			if opts.OnProgress != nil {
				command.Stdout = &progress
			}
			childproc.HideWindow(command)
			command.Stderr = &diagnostics
			input, err = command.StdinPipe()
			if err != nil {
				command = nil
				return err
			}
			if err := command.Start(); err != nil {
				_ = input.Close()
				command = nil
				return fmt.Errorf("start FFmpeg: %w", err)
			}
			stream.output = input
			if err := stream.writeHeader(width, height); err != nil {
				return fmt.Errorf("write video header: %w", err)
			}
		} else if err := emitUntil(frame.Timestamp); err != nil {
			return err
		}
		current = frame
		return nil
	})
	if err != nil {
		return stats, err
	}
	if command == nil {
		return stats, errors.New("recording contains no renderable frames")
	}
	if err := emitUntil(stats.LastTimestamp); err != nil {
		return stats, err
	}
	if emitted == 0 {
		pixels, err := canvas.prepare(current)
		if err != nil {
			return stats, err
		}
		if err := stream.writeSpan(0, 1, pixels); err != nil {
			return stats, err
		}
	}
	closeErr := input.Close()
	waitErr := command.Wait()
	completed = true
	if err := ctx.Err(); err != nil {
		return stats, err
	}
	if waitErr != nil {
		return stats, fmt.Errorf("FFmpeg failed: %w: %s", waitErr, strings.TrimSpace(string(diagnostics.data)))
	}
	if closeErr != nil {
		return stats, closeErr
	}
	if err := publish(temporary.Name(), output, opts.Overwrite); err != nil {
		return stats, err
	}
	if opts.OnProgress != nil {
		opts.OnProgress(time.Duration(stats.LastTimestamp-origin) * time.Millisecond)
	}
	return stats, nil
}

func canvasSize(width, height int) (int, int, error) {
	if width <= 0 || height <= 0 || width > 16384 || height > 16384 || int64(width)*int64(height) > 64*1024*1024 {
		return 0, 0, errors.New("video dimensions must be positive, at most 16384 per side and 64 megapixels")
	}
	return (width + 1) &^ 1, (height + 1) &^ 1, nil
}

type videoCanvas struct {
	width, height             int
	pixels                    []byte
	sourceWidth, sourceHeight int
}

// prepare returns the frame's own storage when the native layout matches
// FFmpeg's rawvideo input. Other frames share a reusable letterboxed canvas.
func (c *videoCanvas) prepare(frame renderer.Frame) ([]byte, error) {
	if err := frame.Validate(); err != nil {
		return nil, err
	}
	if frame.Width == c.width && frame.Height == c.height && frame.Stride == c.width*4 {
		return frame.Data[:c.width*c.height*4], nil
	}
	ratio := min(float64(c.width)/float64(frame.Width), float64(c.height)/float64(frame.Height))
	w, h := max(1, int(float64(frame.Width)*ratio)), max(1, int(float64(frame.Height)*ratio))
	x0, y0 := (c.width-w)/2, (c.height-h)/2
	if c.pixels == nil {
		c.pixels = make([]byte, c.width*c.height*4)
	}
	if c.sourceWidth != frame.Width || c.sourceHeight != frame.Height {
		// All pixels inside the fitted rectangle are replaced below. Clear
		// letterbox bars only when the source geometry changes.
		clear(c.pixels)
		c.sourceWidth, c.sourceHeight = frame.Width, frame.Height
	}
	if w == frame.Width && h == frame.Height {
		for y := 0; y < h; y++ {
			off := ((y0+y)*c.width + x0) * 4
			copy(c.pixels[off:off+w*4], frame.Data[y*frame.Stride:y*frame.Stride+w*4])
		}
		return c.pixels, nil
	}
	status := C.scale_video_frame(
		(*C.uchar)(unsafe.Pointer(&frame.Data[0])), C.int(frame.Width), C.int(frame.Height), C.int(frame.Stride),
		(*C.uchar)(unsafe.Pointer(&c.pixels[0])), C.int(c.width), C.int(c.height), C.int(x0), C.int(y0), C.int(w), C.int(h),
	)
	if status != C.CAIRO_STATUS_SUCCESS {
		return nil, fmt.Errorf("scale video frame: %s", C.GoString(C.cairo_status_to_string(status)))
	}
	return c.pixels, nil
}

// Keep only the tail of FFmpeg's stderr, avoiding unbounded diagnostics memory.
type tailLog struct{ data []byte }

func (log *tailLog) Write(data []byte) (int, error) {
	const limit = 64 * 1024
	n := len(data)
	if len(data) >= limit {
		log.data = append(log.data[:0], data[len(data)-limit:]...)
	} else {
		if excess := len(log.data) + len(data) - limit; excess > 0 {
			log.data = log.data[excess:]
		}
		log.data = append(log.data, data...)
	}
	return n, nil
}
