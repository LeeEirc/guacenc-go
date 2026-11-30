package main

import (
	"bufio"
	"bytes"
	"encoding/json"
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
	"sync"

	"github.com/LeeEirc/guacenc-go/internal/childproc"
	"github.com/LeeEirc/guacenc-go/internal/desktopipc"
)

type desktopState struct {
	Path, Error, ExportStatus                 string
	Position, Duration, Speed, ExportPosition float64
	Playing, Loading, Exporting               bool
}

type session struct {
	changed               chan struct{}
	mu                    sync.Mutex
	wg                    sync.WaitGroup
	closed                bool
	state                 desktopState
	engine                string
	playback, export      *worker
	pixels                []byte
	width, height, stride int
	sequence              uint64
}

type worker struct {
	cmd         *exec.Cmd
	in          io.WriteCloser
	out         io.ReadCloser
	diagnostics bytes.Buffer
	cancelled   bool
}

func newSession() *session {
	executable, _ := os.Executable()
	engine := os.Getenv("GUACENC_ENGINE")
	if engine == "" {
		engine = filepath.Join(filepath.Dir(executable), programName("guacenc"))
	}
	return &session{engine: engine, changed: make(chan struct{}, 1), state: desktopState{Duration: -1, Speed: 1}}
}

func programName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

func (s *session) Changes() <-chan struct{} { return s.changed }

func (s *session) notifyLocked() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *session) start(args ...string) (*worker, error) {
	if s.closed {
		return nil, errors.New("window is closed")
	}
	cmd := exec.Command(s.engine, append([]string{"desktop-worker"}, args...)...)
	childproc.HideWindow(cmd)
	w := &worker{cmd: cmd}
	cmd.Stderr = &w.diagnostics
	var err error
	w.in, err = cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	w.out, err = cmd.StdoutPipe()
	if err != nil {
		w.in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		w.in.Close()
		w.out.Close()
		return nil, fmt.Errorf("start recording engine: %w", err)
	}
	s.wg.Add(1)
	return w, nil
}

func (w *worker) stop() {
	if w != nil && !w.cancelled {
		w.cancelled = true
		w.in.Close()
	}
}

func (w *worker) finish(readErr error) error {
	// Keep draining pixels while the worker processes EOF and removes its
	// temporary recording. Closing stdout early can terminate it mid-cleanup.
	w.in.Close()
	_, _ = io.Copy(io.Discard, w.out)
	w.out.Close()
	err := w.cmd.Wait()
	if err != nil {
		if text := strings.TrimSpace(w.diagnostics.String()); text != "" {
			return errors.New(text)
		}
		return err
	}
	if errors.Is(readErr, io.EOF) {
		return nil
	}
	return readErr
}

func (s *session) Open(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("select a regular recording file")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.export != nil {
		return errors.New("finish or cancel the current export before opening another file")
	}
	w, err := s.start("play", path)
	if err != nil {
		return err
	}
	s.playback.stop()
	s.playback = w
	s.state = desktopState{Path: path, Duration: -1, Speed: 1, Loading: true}
	s.pixels = nil
	s.notifyLocked()
	go s.readPlayback(w)
	return nil
}

func (s *session) readPlayback(w *worker) {
	defer s.wg.Done()
	r := bufio.NewReaderSize(w.out, 64<<10)
	var readErr error
	var decoder desktopipc.Decoder
	for {
		u, pixels, err := decoder.Read(r)
		if err != nil {
			readErr = err
			break
		}
		s.mu.Lock()
		if s.playback != w || s.closed {
			s.mu.Unlock()
			break
		}
		s.state.Position, s.state.Duration, s.state.Speed = u.Position, u.Duration, u.Speed
		s.state.Playing, s.state.Loading, s.state.Error = u.Playing, u.Loading, u.Error
		if pixels != nil {
			s.pixels, s.width, s.height, s.stride = pixels, u.Width, u.Height, u.Stride
			s.sequence++
		}
		s.notifyLocked()
		s.mu.Unlock()
	}
	err := w.finish(readErr)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.playback == w {
		defer s.notifyLocked()
		s.playback = nil
		s.state.Playing, s.state.Loading = false, false
		if err != nil && !w.cancelled {
			s.state.Error = err.Error()
		}
	}
}

func (s *session) Control(action string, value float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.playback == nil || s.closed {
		return errors.New("open a recording first")
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return errors.New("invalid control value")
	}
	switch action {
	case "play", "pause":
	case "speed":
		if value < 0.1 || value > 16 {
			return errors.New("speed must be between 0.1 and 16")
		}
	case "seek":
		if value < 0 {
			return errors.New("negative seek position")
		}
	default:
		return fmt.Errorf("unknown control %q", action)
	}
	return json.NewEncoder(s.playback.in).Encode(desktopipc.Command{Action: action, Value: value})
}

func (s *session) Export(path string, fps int, preset string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Path == "" {
		return errors.New("open a recording first")
	}
	if s.export != nil {
		return errors.New("export already running")
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("choose a new MP4 filename")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	w, err := s.start("video", "-i", s.state.Path, "-o", path, "--fps", strconv.Itoa(fps), "--preset", preset, "--progress")
	if err != nil {
		return err
	}
	s.export = w
	s.state.Exporting, s.state.ExportStatus, s.state.ExportPosition = true, "", 0
	s.notifyLocked()
	go s.readExport(w, path)
	return nil
}

func (s *session) readExport(w *worker, path string) {
	defer s.wg.Done()
	decoder := json.NewDecoder(w.out)
	var readErr error
	for {
		var progress struct {
			Position *float64 `json:"position"`
		}
		if err := decoder.Decode(&progress); err != nil {
			readErr = err
			break
		}
		if progress.Position != nil {
			s.mu.Lock()
			s.state.ExportPosition = *progress.Position
			s.notifyLocked()
			s.mu.Unlock()
		}
	}
	err := w.finish(readErr)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.notifyLocked()
	s.export = nil
	s.state.Exporting = false
	switch {
	case err == nil:
		s.state.ExportStatus = "已导出 " + path
	case w.cancelled:
		s.state.ExportStatus = "已取消导出"
	default:
		s.state.ExportStatus = err.Error()
	}
}

func (s *session) CancelExport()       { s.mu.Lock(); defer s.mu.Unlock(); s.export.stop() }
func (s *session) State() desktopState { s.mu.Lock(); defer s.mu.Unlock(); return s.state }
func (s *session) Frame(after uint64) ([]byte, int, int, int, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if after == s.sequence || s.pixels == nil {
		return nil, 0, 0, 0, after
	}
	return s.pixels, s.width, s.height, s.stride, s.sequence
}
func (s *session) Close() {
	s.mu.Lock()
	s.closed = true
	s.playback.stop()
	s.export.stop()
	s.mu.Unlock()
	s.wg.Wait()
}
