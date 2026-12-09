package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"time"

	"github.com/LeeEirc/guacenc-go/internal/desktopipc"
	"github.com/LeeEirc/guacenc-go/internal/player"
	"github.com/LeeEirc/guacenc-go/internal/renderer"
)

// Each window owns its engine via anonymous pipes. EOF cancels playback or
// export even when the window exits unexpectedly.
func desktopWorker(ctx context.Context, args []string, out, stderr io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if len(args) > 0 && args[0] == "video" {
		go func() { _, _ = io.Copy(io.Discard, os.Stdin); cancel() }()
		return run(ctx, args, out, stderr)
	}
	if len(args) != 2 || args[0] != "play" {
		return errors.New("invalid desktop worker arguments")
	}
	commands := make(chan desktopipc.Command, 8)
	go func() {
		defer cancel()
		defer close(commands)
		decoder := json.NewDecoder(os.Stdin)
		for {
			var c desktopipc.Command
			if decoder.Decode(&c) != nil {
				return
			}
			select {
			case commands <- c:
			case <-ctx.Done():
				return
			}
		}
	}()
	path, cleanup, err := renderer.PrepareInput(ctx, args[1], renderer.Options{SkipDamagedImages: true})
	if err != nil {
		return err
	}
	defer cleanup()
	p := player.NewNative(ctx, path)
	defer p.Close()
	buffer := bufio.NewWriterSize(out, 32<<10)
	encoder := json.NewEncoder(buffer)
	var released, lastSent *image.RGBA
	var previous player.State
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	tracking := true
	for {
		state, frame := p.TakeSnapshot(released)
		released = nil
		if moving := state.Playing && !state.Loading; moving != tracking {
			if moving {
				tick.Reset(200 * time.Millisecond)
			} else {
				tick.Stop()
			}
			tracking = moving
		}
		if state != previous {
			update := desktopipc.Update{State: desktopipc.State{Position: state.Position, Duration: state.Duration, Speed: state.Speed, Playing: state.Playing, Loading: state.Loading, Error: state.Error}}
			pixels := update.Pixels(lastSent, frame)
			if err := encoder.Encode(update); err != nil {
				return err
			}
			if len(pixels) > 0 {
				if _, err := buffer.Write(pixels); err != nil {
					return err
				}
			}
			if frame != nil {
				released = lastSent
				lastSent = frame
			}
			if err := buffer.Flush(); err != nil {
				return err
			}
			previous = state
		}
		select {
		case <-ctx.Done():
			return nil
		case <-p.Changes():
		case c, ok := <-commands:
			if !ok {
				return nil
			}
			switch c.Action {
			case "play":
				p.Resume()
			case "pause":
				p.Pause()
			case "seek":
				err = p.Seek(c.Value)
			case "speed":
				err = p.SetSpeed(c.Value)
			default:
				err = fmt.Errorf("unknown desktop command %q", c.Action)
			}
			if err != nil {
				return err
			}
		case <-tick.C:
		}
	}
}
