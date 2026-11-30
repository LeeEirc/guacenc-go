//go:build linux || darwin

package renderer

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

func TestLockHelper(t *testing.T) {
	path := os.Getenv("GUACENC_TEST_LOCK_PATH")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	lock := syscall.Flock_t{Type: syscall.F_WRLCK, Whence: 0, Start: 0, Len: 0}
	if err := syscall.FcntlFlock(f.Fd(), syscall.F_SETLK, &lock); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	_, _ = io.Copy(io.Discard, os.Stdin)
}

func TestRecordingLockAndForce(t *testing.T) {
	path := writeRecording(t, recording(255, 0, 0, 255))
	process := exec.Command(os.Args[0], "-test.run=^TestLockHelper$")
	process.Env = append(os.Environ(), "GUACENC_TEST_LOCK_PATH="+path)
	stdin, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	process.Stderr = os.Stderr
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { stdin.Close(); process.Wait() }()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("lock helper: %q, %v", line, err)
	}
	if _, err := Render(context.Background(), path, Options{}, func(Frame) error { return nil }); err == nil || !strings.Contains(err.Error(), "lock") {
		t.Fatalf("locked recording result: %v", err)
	}
	if stats, err := Render(context.Background(), path, Options{Force: true}, func(Frame) error { return nil }); err != nil || stats.Frames != 3 {
		t.Fatalf("force render: %v, %+v", err, stats)
	}
}
