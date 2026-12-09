package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/LeeEirc/guacenc-go/internal/export"
	"github.com/LeeEirc/guacenc-go/internal/player"
	"github.com/LeeEirc/guacenc-go/internal/renderer"
)

var version = "dev"
var commit = "unknown"
var buildDate = "unknown"

const usage = `guacenc — render and play Guacamole recordings

Usage:
  guacenc frames   -i recording -o directory [--format png|rgba] [--all-syncs]
  guacenc snapshot -i recording -o frame.png [--at 30s]
  guacenc video    -i recording -o video.mp4 [--fps 30] [--size 1920x1080]
  guacenc play     -i recording [--listen 127.0.0.1:0] [--no-open]
  guacenc info     -i recording
  guacenc version

Input may be a Guacamole recording with any extension, or gzip-compressed.
Only video export requires FFmpeg. Use COMMAND --help for more options.
`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "guacenc:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(out, usage)
		return nil
	}
	if args[0] == "desktop-worker" {
		return desktopWorker(ctx, args[1:], out, stderr)
	}
	if args[0] == "version" || args[0] == "--version" {
		fmt.Fprintf(out, "guacenc %s (%s, %s)\n%s; Guacamole %s; %s/%s\n", version, commit, buildDate, runtime.Version(), renderer.UpstreamVersion(), runtime.GOOS, runtime.GOARCH)
		return nil
	}
	command := args[0]
	switch command {
	case "frames", "snapshot", "video", "play", "info":
	default:
		return fmt.Errorf("unknown command %q; use --help", command)
	}
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var input, output string
	var force bool
	fs.StringVar(&input, "i", "", "input recording")
	fs.StringVar(&input, "input", "", "input recording")
	fs.BoolVar(&force, "force", false, "bypass the recording's advisory read lock")
	if command != "play" && command != "info" {
		fs.StringVar(&output, "o", "", "output path")
		fs.StringVar(&output, "output", "", "output path")
	}
	format := "png"
	allSyncs := false
	at := "0s"
	fps := 30
	size := ""
	var ffmpeg string
	preset := "medium"
	progress := false
	overwrite := false
	listen := "127.0.0.1:0"
	noOpen := false
	speed := 1.0
	switch command {
	case "frames":
		fs.StringVar(&format, "format", "png", "png or rgba")
		fs.BoolVar(&allSyncs, "all-syncs", false, "emit unchanged presentations too")
	case "snapshot":
		fs.StringVar(&at, "at", "0s", "relative timestamp: 30s, 1m30s, or 00:01:30")
	case "video":
		fs.StringVar(&preset, "preset", "medium", "libx264 encoding speed preset")
		fs.BoolVar(&progress, "progress", false, "emit processed timeline seconds as JSON lines during encoding")
		fs.IntVar(&fps, "fps", 30, "output frames per second")
		fs.StringVar(&size, "size", "", "fixed output canvas WIDTHxHEIGHT (default: first frame, padded to even dimensions)")
		fs.StringVar(&ffmpeg, "ffmpeg", "", "FFmpeg executable (default: bundled encoder, then ffmpeg on PATH)")
		fs.BoolVar(&overwrite, "overwrite", false, "replace an existing output after successful encoding")
	case "play":
		fs.StringVar(&listen, "listen", "127.0.0.1:0", "loopback host:port; 0 chooses a free port")
		fs.BoolVar(&noOpen, "no-open", false, "print URL without opening browser")
		fs.Float64Var(&speed, "speed", 1, "initial playback speed (0.1–16)")
	}
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if input == "" {
		return errors.New("--input is required")
	}
	if info, err := os.Stat(input); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("input must be a regular file")
	}
	if command != "play" && command != "info" && output == "" {
		return errors.New("--output is required")
	}
	var stats renderer.Stats
	var err error
	switch command {
	case "frames":
		stats, err = export.Frames(ctx, input, output, export.FramesOptions{Format: format, AllSyncs: allSyncs, Force: force})
	case "snapshot":
		var timestamp time.Duration
		timestamp, err = parseTime(at)
		if err == nil {
			err = export.Snapshot(ctx, input, output, timestamp, force)
		}
		if err == nil {
			fmt.Fprintln(out, output)
		}
		return err
	case "video":
		var width, height int
		if size != "" {
			parts := strings.Split(size, "x")
			if len(parts) != 2 {
				return errors.New("size must be WIDTHxHEIGHT")
			}
			width, err = strconv.Atoi(parts[0])
			if err != nil {
				return errors.New("invalid width")
			}
			height, err = strconv.Atoi(parts[1])
			if err != nil || width <= 0 || height <= 0 {
				return errors.New("size dimensions must be positive")
			}
		}
		opts := export.VideoOptions{FPS: fps, Width: width, Height: height, FFmpeg: ffmpeg, Force: force, Overwrite: overwrite, Preset: preset}
		if progress {
			encoder := json.NewEncoder(out)
			opts.OnProgress = func(d time.Duration) { _ = encoder.Encode(map[string]float64{"position": d.Seconds()}) }
		}
		stats, err = export.Video(ctx, input, output, opts)
	case "info":
		stats, err = renderer.Inspect(ctx, input, renderer.Options{Force: force})
	case "play":
		return play(ctx, input, listen, force, noOpen, speed, out, stderr)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(stats)
}

func parseTime(value string) (time.Duration, error) {
	if strings.Contains(value, ":") {
		parts := strings.Split(value, ":")
		if len(parts) < 2 || len(parts) > 3 {
			return 0, errors.New("invalid timestamp")
		}
		seconds := 0.0
		for i, part := range parts {
			n, err := strconv.ParseFloat(part, 64)
			if err != nil || n < 0 || (i > 0 && n >= 60) {
				return 0, errors.New("invalid timestamp")
			}
			seconds = seconds*60 + n
		}
		value = strconv.FormatFloat(seconds, 'f', -1, 64) + "s"
	} else if _, err := strconv.ParseFloat(value, 64); err == nil {
		value += "s"
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 {
		return 0, errors.New("timestamp must be a nonnegative duration")
	}
	return d, nil
}

func play(ctx context.Context, input, address string, force, noOpen bool, speed float64, out, stderr io.Writer) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if host == "localhost" {
		host = "127.0.0.1"
		_, port, _ := net.SplitHostPort(address)
		address = net.JoinHostPort(host, port)
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("play --listen must use a loopback address")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	defer listener.Close()
	p := player.New(ctx, input, force)
	defer p.Close()
	if err := p.SetSpeed(speed); err != nil {
		return err
	}
	handler, token, err := p.Handler()
	if err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second}
	url := "http://" + listener.Addr().String() + "/?token=" + token
	fmt.Fprintln(out, url)
	fmt.Fprintln(stderr, "Playback server started. Press Ctrl+C to stop.")
	if !noOpen {
		if err := openBrowser(url); err != nil {
			fmt.Fprintln(stderr, "Open the printed URL in your browser:", err)
		}
	}
	stopped := make(chan struct{})
	defer close(stopped)
	go func() {
		select {
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			server.Shutdown(shutdown)
		case <-stopped:
		}
	}()
	err = server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
func openBrowser(url string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	if err := command.Start(); err != nil {
		return err
	}
	go command.Wait()
	return nil
}
