// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"errors"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/s3"
)

// probes counts the writes, which only a probe does here.
type probes struct {
	Service
	n int
}

func (p *probes) Save(key, data string) error { p.n++; return p.Service.Save(key, data) }

func TestRefusals(t *testing.T) {
	dir := t.TempDir()
	disk, err := NewNested(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.Save("there", probeData); err != nil {
		t.Fatal(err)
	}
	bucket, r := &probes{Service: unlisted{disk}}, &Refusals{}
	if data, err := r.LoadRaw(bucket, "there"); err != nil || string(data) != "probe" || bucket.n != 0 {
		t.Errorf("a file that is there: %q, %v, after %d probes", data, err, bucket.n)
	}
	for range 3 {
		if _, err := r.LoadRaw(bucket, "lost"); !errors.Is(err, fs.ErrNotExist) || Refused(err) {
			t.Errorf("a lost file: %v", err)
		}
	}
	if bucket.n != 1 {
		t.Errorf("probed %d times, want once", bucket.n)
	}
	if left, err := filepath.Glob(filepath.Join(dir, "probe", "*")); err != nil || len(left) != 0 {
		t.Errorf("the probe left %v, %v", left, err)
	}
	// One that refuses files it holds says nothing of whether they are there.
	if _, err := (&Refusals{}).LoadRaw(unreadable{Service: disk, err: s3.ErrAccessDenied}, "there"); !Refused(err) || errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a bucket that lets nothing be read: %v", err)
	}
}
