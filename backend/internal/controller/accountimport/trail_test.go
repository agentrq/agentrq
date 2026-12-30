// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// audited are the audit lines f writes, and all it logs.
func audited(t *testing.T, f func()) (lines []map[string]any, all string) {
	t.Helper()
	var out bytes.Buffer
	old := log.Logger
	log.Logger = zerolog.New(&out)
	defer func() { log.Logger = old }()
	f()
	for _, raw := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var l map[string]any
		if err := json.Unmarshal([]byte(raw), &l); err != nil {
			t.Fatalf("not JSON: %q", raw)
		}
		if l["audit"] == float64(1) {
			lines = append(lines, l)
		}
	}
	return lines, out.String()
}

// The trail of an import: its file stored, approved, how it ended, and its file
// deleted, each with the job, the file's sum, and who and which account; never
// a text of the file, nor its key.
func TestAnImportIsAudited(t *testing.T) {
	secret := "what the file says"
	for name, tc := range map[string]struct {
		bring   func() (entity.AccountImported, error)
		reason  string
		counted bool
	}{
		"done": {func() (entity.AccountImported, error) {
			return entity.AccountImported{Tasks: 3, Skipped: []string{secret}}, nil
		}, "", true},
		"refused": {func() (entity.AccountImported, error) {
			return entity.AccountImported{}, &entity.AccountImportRefused{Problems: []string{secret}}
		}, "refused", false},
		"account deleted": {func() (entity.AccountImported, error) { return entity.AccountImported{}, base.ErrNoAccount }, "account_deleted", false},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			e.importer.bring = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) { return tc.bring() }
			key := ""
			lines, all := audited(t, func() {
				e.queued(t)
				for k := range e.stored(t) {
					key = k
				}
				e.next(context.Background())
			})
			var said []string
			for _, l := range lines {
				said = append(said, l["action"].(string))
				if l["job_id"] != monoflake.ID(e.last(t).ID).String() || len(l["sha256"].(string)) != 64 {
					t.Errorf("a line is %v", l)
				}
			}
			if got := strings.Join(said, " "); got != "account.import.file.store account.import.approve account.import account.import.file.delete" {
				t.Fatalf("audited %s", got)
			}
			if stored, deleted := lines[0], lines[3]; stored["file"] == "" || stored["file"] != deleted["file"] {
				t.Errorf("the file is %v, then %v", stored["file"], deleted["file"])
			}
			ended := lines[2]
			if reason, _ := ended["reason"].(string); reason != tc.reason || ended["user_id"] == nil || ended["account_id"] == nil || tc.counted && (ended["tasks"] != float64(3) || ended["skipped"] != float64(1)) {
				t.Errorf("ended as %v", ended)
			}
			if key == "" || strings.Contains(all, key) || strings.Contains(all, secret) {
				t.Errorf("the log has the file's key, or a text of it: %s", all)
			}
		})
	}
}

// One that fails for good, or is given up, says which, and a retry says nothing.
func TestAFailedImportIsAudited(t *testing.T) {
	for want, attempts := range map[string]int{"failed": maxAttempts - 1, "given_up": maxAttempts, "": 0} {
		e := newEnv(t)
		e.queued(t)
		e.importer.bring = func(context.Context, entity.AccountImportRequest) (entity.AccountImported, error) {
			return entity.AccountImported{}, boom
		}
		if err := e.db.Model(&model.AccountImportJob{}).Where("true").Update("attempts", attempts).Error; err != nil {
			t.Fatal(err)
		}
		lines, _ := audited(t, func() { e.next(context.Background()) })
		if want == "" {
			if len(lines) != 0 {
				t.Errorf("a retry is audited as %v", lines)
			}
			continue
		}
		if len(lines) != 2 || lines[0]["action"] != "account.import" || lines[0]["reason"] != want {
			t.Errorf("%s: audited as %v", want, lines)
		}
	}
}

// An add-on's file has names of its own, and says of what it is.
func TestAnAddOnsImportIsAudited(t *testing.T) {
	j := entity.AccountImportJob{ID: 9, Kind: "team", Of: 500}
	lines, _ := audited(t, func() {
		approvedLine(context.Background(), j)
		endedLine(context.Background(), j, nil)
		endedLine(context.Background(), entity.AccountImportJob{ID: 9, Kind: addon.AccountFileKind}, nil)
	})
	of := monoflake.ID(500).String()
	if len(lines) != 3 || lines[0]["action"] != "account.data_file.import.approve" || lines[0]["of"] != of ||
		lines[1]["action"] != "account.data_file.import" || lines[1]["kind"] != "team" || lines[1]["of"] != of || lines[2]["action"] != "account.import" || lines[2]["kind"] != nil {
		t.Errorf("audited as %v", lines)
	}
}

// A commit whose reply was lost may count, and then nothing else tells of it:
// an approval and an end have their line all the same.
func TestALostReplyLeavesTheLine(t *testing.T) {
	e := newEnv(t)
	e.store.fail["create"] = base.ErrCommit
	lines, _ := audited(t, func() { _, _ = e.Upload(context.Background(), upload(export(t), true)) })
	if len(lines) != 2 || lines[1]["action"] != "account.import.approve" {
		t.Errorf("an approval is audited as %v", lines)
	}
	e = newEnv(t)
	e.queued(t)
	for name, tc := range map[string]struct {
		err   error
		lines int
	}{"lost": {base.ErrCommit, 1}, "failed": {boom, 0}} {
		e.store.fail["finish"] = tc.err
		if err := e.db.Model(&model.AccountImportJob{}).Where("true").Update("status", model.AccountImportQueued).Error; err != nil {
			t.Fatal(err)
		}
		lines, _ = audited(t, func() { e.next(context.Background()) })
		if len(lines) != tc.lines || tc.lines == 1 && (lines[0]["action"] != "account.import" || lines[0]["outcome"] != "success") {
			t.Errorf("%s: an end is audited as %v", name, lines)
		}
	}
}
