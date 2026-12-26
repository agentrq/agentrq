// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package recovery

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// lines runs f and returns the log lines it wrote.
func lines(t *testing.T, f func()) []map[string]any {
	t.Helper()
	var buf bytes.Buffer
	old := zlog.Logger
	zlog.Logger = zerolog.New(&buf)
	defer func() { zlog.Logger = old }()
	f()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func wantLine(t *testing.T, got []map[string]any, what string) {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("lines = %v", got)
	}
	l := got[0]
	stack, _ := l["stack"].(string)
	if l["level"] != "error" || l["in"] != what || l["panic"] != "boom" || !strings.Contains(stack, "recovery_test.go") {
		t.Fatalf("line = %v", l)
	}
}

func TestLog(t *testing.T) {
	ran := 0
	wantLine(t, lines(t, func() {
		defer Log("the work", func() { ran++ }, func() { ran++ })
		panic("boom")
	}), "the work")
	if ran != 2 {
		t.Fatalf("ran = %d", ran)
	}
	if got := lines(t, func() { defer Log("quiet", func() { ran++ }) }); got != nil || ran != 2 {
		t.Fatalf("without a panic: lines %v, ran %d", got, ran)
	}
}

func TestInto(t *testing.T) {
	run := func(f func()) (err error) {
		defer Into(&err, "the work")
		f()
		return nil
	}
	var err error
	wantLine(t, lines(t, func() { err = run(func() { panic("boom") }) }), "the work")
	if !errors.Is(err, ErrPanicked) || err.Error() != string(ErrPanicked) {
		t.Fatalf("err = %v", err)
	}
	if err := run(func() {}); err != nil {
		t.Fatalf("without a panic: %v", err)
	}
}

// written receives each log line.
type written chan []byte

func (w written) Write(p []byte) (int, error) {
	w <- bytes.Clone(p)
	return len(p), nil
}

func TestGo(t *testing.T) {
	w := make(written, 1)
	old := zlog.Logger
	zlog.Logger = zerolog.New(w)
	defer func() { zlog.Logger = old }()

	Go("the work", func() { panic("boom") })
	var line map[string]any
	if err := json.Unmarshal(<-w, &line); err != nil {
		t.Fatal(err)
	}
	wantLine(t, []map[string]any{line}, "the work")
}
