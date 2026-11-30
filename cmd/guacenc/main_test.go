package main

import (
	"bytes"
	"context"
	"testing"
	"time"
)

func TestParseTime(t *testing.T) {
	for input, want := range map[string]time.Duration{"30": 30 * time.Second, "1m30s": 90 * time.Second, "00:01:30.5": 90500 * time.Millisecond, "1:30": 90 * time.Second} {
		got, err := parseTime(input)
		if err != nil || got != want {
			t.Fatalf("%s: %s %v", input, got, err)
		}
	}
	for _, input := range []string{"-1", "nope", "1:61", "NaN", "+Inf"} {
		if _, err := parseTime(input); err == nil {
			t.Fatal(input)
		}
	}
}
func TestHelpAndVersion(t *testing.T) {
	for _, args := range [][]string{nil, {"--help"}, {"version"}} {
		var output bytes.Buffer
		if err := run(context.Background(), args, &output, &output); err != nil || output.Len() == 0 {
			t.Fatal(args, err)
		}
	}
}
