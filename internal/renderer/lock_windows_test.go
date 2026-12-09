//go:build windows

package renderer

import (
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

func TestWindowsRecordingLock(t *testing.T) {
	path := writeRecording(t, recording(255, 0, 0, 255))
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Keep the two-byte compression probe readable, but hold an exclusive
	// writer lock on the remainder, as Windows enforces byte locks on reads.
	rangeStart := syscall.Overlapped{Offset: 2}
	lockFileEx := syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")
	if ok, _, err := lockFileEx.Call(f.Fd(), 3 /* EXCLUSIVE | FAIL_IMMEDIATELY */, 0,
		0xffffffff, 0, uintptr(unsafe.Pointer(&rangeStart))); ok == 0 {
		t.Fatal(err)
	}
	for _, inspect := range []bool{false, true} {
		var err error
		if inspect {
			_, err = Inspect(context.Background(), path, Options{})
		} else {
			_, err = Render(context.Background(), path, Options{}, func(Frame) error { return nil })
		}
		if err == nil || !strings.Contains(err.Error(), "Cannot lock recording") {
			t.Fatalf("inspect=%v: expected recording lock error, got %v", inspect, err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	stats, err := Render(context.Background(), path, Options{}, func(Frame) error { return nil })
	if err != nil || stats.Frames != 3 {
		t.Fatalf("render after releasing writer lock: %+v, %v", stats, err)
	}
}
