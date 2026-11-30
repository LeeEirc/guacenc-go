package export

import (
	"bytes"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// os/exec copies FFmpeg's stdout to this writer and joins the copy before
// Wait returns. Keep only the short prefix needed for a progress field even
// if a user-supplied encoder prints a long diagnostic without a newline.
type videoProgress struct {
	report func(time.Duration)
	limit  atomic.Int64 // most recent source timestamp sent, in microseconds
	last   int64
	line   []byte
}

func (p *videoProgress) Write(data []byte) (int, error) {
	n := len(data)
	for len(data) > 0 {
		part, rest, complete := bytes.Cut(data, []byte{'\n'})
		p.line = append(p.line, part[:min(len(part), 80-len(p.line))]...)
		data = rest
		if complete {
			if value, ok := strings.CutPrefix(string(p.line), "out_time_us="); ok {
				us, err := strconv.ParseInt(strings.TrimSpace(value), 10, 64)
				us = min(us, p.limit.Load())
				if err == nil && us > p.last {
					p.last = us
					p.report(time.Duration(us) * time.Microsecond)
				}
			}
			p.line = p.line[:0]
		}
	}
	return n, nil
}
