// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
)

// An old finished task that a doc links to or shows a file of stays, whichever
// way the doc writes the address, and so does a run that alone still names the file of a
// schedule deleted by hand. The rest go, as many as were counted, and nothing
// is written to the log as an error.
func TestFinishedTasksWhoseFilesDocsShow(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			dir := t.TempDir()
			s := filing{Server: start(t, Options{Postgres: onPostgres, Config: map[string]string{"storage": "dir: " + dir}})}
			s.kept = func() []string {
				names, err := filepath.Glob(filepath.Join(dir, "artifacts", "w-*", "*", "*"))
				s.must(err)
				return names
			}
			s.AddUser(1, "root")
			const ws = int64(3001)
			s.AddWorkspace(ws, 1, "mine")
			address := func(o ownedTask) string { return "/storage/artifacts/w-" + o.workspace + "/" + o.id + "/" + o.file }

			plain, escaped, coded, commented, free := s.task(ws, ""), s.task(ws, ""), s.task(ws, ""), s.task(ws, ""), s.task(ws, "")
			linked, entity, html, elsewhere := s.task(ws, ""), s.task(ws, ""), s.task(ws, ""), s.task(ws, "")
			schedule, unseen := s.task(ws, "30 3 15 6 *"), s.task(ws, "30 3 15 6 *")
			run, other := s.run(schedule, 1), s.run(unseen, 1)
			body, err := json.Marshal(map[string]string{"title": "d", "markdown": strings.Join([]string{
				"![](" + address(plain) + ")", "![](" + strings.ReplaceAll(address(escaped), "-", `\-`) + ")",
				"![](https://files.example" + strings.ReplaceAll(address(coded), "-", "%2D") + ")", "![](" + address(schedule) + ")",
				"Done in [this one](https://old.example" + linked.path() + ") and " + strings.ReplaceAll(entity.path(), "/", "&#47;"), `<a href="` + html.path() + `">x</a>`,
			}, "\n")})
			s.must(err)
			code, answer := s.Call(1, http.MethodPost, "/pano", string(body))
			var rs struct{ Doc struct{ ID string } }
			if code/100 != 2 || json.Unmarshal([]byte(answer), &rs) != nil {
				t.Fatalf("saving a doc: %d %s", code, answer)
			}
			if code, answer := s.Call(1, http.MethodPost, "/pano/"+rs.Doc.ID+"/comments", `{"body":"see `+address(commented)+` and `+elsewhere.path()+`"}`); code/100 != 2 {
				t.Fatalf("commenting: %d %s", code, answer)
			}
			s.delete(schedule.path())
			s.delete(unseen.path())
			for _, o := range []ownedTask{plain, escaped, coded, commented, linked, entity, html, elsewhere, free, run, other} {
				s.must(s.DB().Model(&model.Task{ID: monoflake.IDFromBase62(o.id).Int64()}).
					UpdateColumns(map[string]any{"status": "completed", "updated_at": time.Now().Add(-100 * 24 * time.Hour)}).Error)
			}

			h, before := s.Host("probe"), time.Now().Add(-90*24*time.Hour)
			if n, err := h.CountFinishedTasks(t.Context(), 1, before); err != nil || n != 2 {
				t.Errorf("counted %d, %v, want 2", n, err)
			}
			if n, last, err := h.DeleteFinishedTasks(t.Context(), 1, before, 0, 100); err != nil || n != 2 || last != 0 {
				t.Errorf("deleted %d up to %d, %v, want 2", n, last, err)
			}
			s.holds("after the clean-up", plain, escaped, coded, commented, linked, entity, html, elsewhere, schedule)
			if n, err := h.CountFinishedTasks(t.Context(), 1, before); err != nil || n != 0 {
				t.Errorf("counted %d, %v after it, want none", n, err)
			}
			for _, l := range s.Log() {
				// The notification of a task made and deleted at once may come
				// too late to read it, and then tells nobody.
				if l["message"] == "[notification] failed to get task" && l["error"] == base.ErrNotFound.Error() {
					continue
				}
				if l["level"] == "error" {
					t.Errorf("logged %v", l)
				}
			}
		})
	}
}
