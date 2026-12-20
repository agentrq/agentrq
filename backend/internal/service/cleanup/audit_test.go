// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package cleanup

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
)

// A cleanup that deleted files writes one line with how many, as the
// server's own work, naming no file; one that deleted none writes nothing.
func TestCleanupIsAudited(t *testing.T) {
	old := zlog.Logger
	t.Cleanup(func() { zlog.Logger = old })
	var buf bytes.Buffer
	zlog.Logger = zerolog.New(&buf)
	lines := func() []map[string]any {
		var out []map[string]any
		sc := bufio.NewScanner(bytes.NewReader(buf.Bytes()))
		for sc.Scan() {
			var l map[string]any
			if json.Unmarshal(sc.Bytes(), &l) == nil && l["audit"] == float64(1) {
				out = append(out, l)
			}
		}
		buf.Reset()
		return out
	}

	dir := t.TempDir()
	then := time.Now().Add(-10 * 24 * time.Hour)
	writeTestFile(t, filepath.Join(dir, "secret-name"), then)
	nested := filepath.Join(dir, ArtifactsDir, "w-1", "2", "a")
	if err := os.MkdirAll(filepath.Dir(nested), 0755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, nested, then)
	svc := &service{storageDir: dir, retentionPeriod: 7 * 24 * time.Hour}

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(buf.Bytes(), []byte("\n")) {
		if bytes.Contains(line, []byte(`"audit":1`)) && bytes.Contains(line, []byte("secret-name")) {
			t.Errorf("a file name reached an audit line: %s", line)
		}
	}
	got := lines()
	if len(got) != 1 {
		t.Fatalf("lines %v", got)
	}
	l := got[0]
	if l["action"] != "workspace.attachment.sweep" || l["outcome"] != "success" || l["actor"] != "system" || l["request_source"] != "internal" || l["deleted"] != float64(2) {
		t.Errorf("line %v", l)
	}
	if _, ok := l["user_id"]; ok {
		t.Errorf("a sweep of every account names one: %v", l)
	}

	if err := svc.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := lines(); len(got) != 0 {
		t.Errorf("a run that deleted nothing wrote %v", got)
	}
}
