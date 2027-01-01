// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// bucket stands in for an S3 bucket, addressed path-style.
type bucket struct {
	mu      sync.Mutex
	objects map[string][]byte
	// putting runs before a file is stored.
	putting func()
}

func (b *bucket) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	putting := b.putting
	b.putting = nil
	b.mu.Unlock()
	if r.Method == http.MethodPut && putting != nil {
		putting()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	key := strings.TrimPrefix(r.URL.Path, "/files/")
	switch r.Method {
	case http.MethodPut:
		b.objects[key], _ = io.ReadAll(r.Body)
	case http.MethodDelete:
		delete(b.objects, key)
		w.WriteHeader(http.StatusNoContent)
	default:
		data, ok := b.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
			return
		}
		_, _ = w.Write(data)
	}
}

// filing is a server whose attachments a test can see, kept on disk or in a
// bucket.
type filing struct {
	*Server
	bucket *bucket // nil on disk
	// kept lists the attachment files, each as w-<workspace>/<task>/<id>.
	kept func() []string
}

// filed runs test on each database, with attachments on disk and in a bucket.
func filed(t *testing.T, test func(t *testing.T, s filing)) {
	for _, onPostgres := range []bool{false, true} {
		for _, store := range []string{"local", "s3"} {
			t.Run(fmt.Sprintf("postgres=%v/%s", onPostgres, store), func(t *testing.T) {
				dir := t.TempDir()
				config := map[string]string{"storage": "dir: " + dir}
				kept := func() (keys []string) {
					root := filepath.Join(dir, "artifacts")
					_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
						if err == nil && !d.IsDir() {
							key, _ := filepath.Rel(root, path)
							keys = append(keys, filepath.ToSlash(key))
						}
						return nil
					})
					return keys
				}
				var b *bucket
				if store == "s3" {
					b = &bucket{objects: map[string][]byte{}}
					host := httptest.NewServer(b)
					t.Cleanup(host.Close)
					config["s3"] = fmt.Sprintf("endpoint: %q\nbucket: files\nregion: us-east-1\naccessKey: key\nsecretAccessKey: secret", host.URL)
					config["artifacts"] = "storage: s3"
					kept = func() (keys []string) {
						b.mu.Lock()
						defer b.mu.Unlock()
						for key := range b.objects {
							keys = append(keys, strings.TrimPrefix(key, "artifacts/"))
						}
						slices.Sort(keys)
						return keys
					}
				}
				s := Start(t, Options{Postgres: onPostgres, Config: config})
				s.AddUser(1, "root")
				test(t, filing{s, b, kept})
			})
		}
	}
}

// ownedTask is a task made through the API, and its one file.
type ownedTask struct{ workspace, id, file string }

func (o ownedTask) path() string { return "/workspaces/" + o.workspace + "/tasks/" + o.id }

func (s filing) task(workspace int64, cron string) ownedTask {
	s.t.Helper()
	body := `{"task":{"createdBy":"human","assignee":"human","title":"t","cronSchedule":"` + cron +
		`","attachments":[{"filename":"a.txt","mimeType":"text/plain","data":"` + base64.StdEncoding.EncodeToString([]byte("notes")) + `"}]}}`
	code, answer := s.Call(1, http.MethodPost, "/workspaces/"+b62(workspace)+"/tasks", body)
	var rs struct {
		Task struct {
			ID          string
			Attachments []struct{ ID string }
		}
	}
	if code/100 != 2 || json.Unmarshal([]byte(answer), &rs) != nil || len(rs.Task.Attachments) != 1 {
		s.t.Fatalf("making a task: %d %s", code, answer)
	}
	return ownedTask{b62(workspace), rs.Task.ID, rs.Task.Attachments[0].ID}
}

// run makes a run of the schedule, as the scheduler does: it names the
// schedule's own files.
func (s filing) run(schedule ownedTask, n int) ownedTask {
	s.t.Helper()
	var parent model.Task
	s.must(s.DB().First(&parent, monoflake.IDFromBase62(schedule.id).Int64()).Error)
	child := parent
	child.ID, child.ParentID, child.CronSchedule, child.Status = parent.ID+int64(n), parent.ID, "", "notstarted"
	child.CreatedAt = parent.CreatedAt.Add(0)
	child.CreatedAt = child.CreatedAt.AddDate(0, 0, n)
	s.must(s.DB().Omit("Messages", "ToolCalls").Create(&child).Error)
	return ownedTask{schedule.workspace, b62(child.ID), schedule.file}
}

// reads is the status and content the API answers for the task's file.
func (s filing) reads(o ownedTask) (int, string) {
	s.t.Helper()
	return s.Call(1, http.MethodGet, o.path()+"/attachments/"+o.file, "")
}

func (s filing) delete(path string) {
	s.t.Helper()
	if code, answer := s.Call(1, http.MethodDelete, path, ""); code/100 != 2 {
		s.t.Fatalf("DELETE %s: %d %s", path, code, answer)
	}
}

func (s filing) move(o ownedTask, to int64) ownedTask {
	s.t.Helper()
	if code, answer := s.Call(1, http.MethodPatch, o.path()+"/workspace", `{"workspace":{"value":"`+b62(to)+`"}}`); code/100 != 2 {
		s.t.Fatalf("moving a task: %d %s", code, answer)
	}
	o.workspace = b62(to)
	return o
}

func (s filing) holds(what string, want ...ownedTask) {
	s.t.Helper()
	got := s.kept()
	files := make([]string, len(got))
	for i, key := range got {
		files[i] = key[strings.LastIndex(key, "/")+1:]
	}
	wanted := make([]string, len(want))
	for i, o := range want {
		wanted[i] = o.file
	}
	slices.Sort(files)
	slices.Sort(wanted)
	if !slices.Equal(files, wanted) {
		s.t.Errorf("%s: the files kept are %v, want those of %v", what, got, wanted)
	}
}

const one, two = int64(2001), int64(2002)

// A schedule's runs name its files: each stays until the last task naming it
// goes, in whatever order they go.
func TestARunKeepsItsSchedulesFiles(t *testing.T) {
	filed(t, func(t *testing.T, s filing) {
		s.AddWorkspace(one, 1, "one")
		for _, scheduleFirst := range []bool{true, false} {
			schedule := s.task(one, "30 3 15 6 *")
			runs := []ownedTask{s.run(schedule, 1), s.run(schedule, 2)}
			order := []ownedTask{schedule, runs[0], runs[1]}
			if !scheduleFirst {
				order = []ownedTask{runs[0], runs[1], schedule}
			}
			for i, gone := range order {
				for _, left := range order[i:] {
					if code, got := s.reads(left); code != http.StatusOK || got != "notes" {
						t.Errorf("schedule first %v, %d deleted: a task left reads %d %s", scheduleFirst, i, code, got)
					}
				}
				s.holds("before the last goes", schedule)
				s.delete(gone.path())
			}
			s.holds("after the last went")
		}
	})
}

// A workspace takes with it the files of the tasks moved into it, and leaves
// those a task elsewhere still names.
func TestDeletingAWorkspaceAndItsFiles(t *testing.T) {
	filed(t, func(t *testing.T, s filing) {
		s.AddWorkspace(one, 1, "one")
		s.AddWorkspace(two, 1, "two")
		s.move(s.task(one, ""), two)
		schedule := s.task(two, "30 3 15 6 *")
		run := s.move(s.run(schedule, 1), one)
		stays := s.task(one, "")

		s.delete("/workspaces/" + b62(two))
		s.holds("with the workspace gone", schedule, stays)
		if code, got := s.reads(run); code != http.StatusOK || got != "notes" {
			t.Errorf("the run moved away reads %d %s", code, got)
		}
		s.delete(run.path())
		s.holds("with the run gone", stays)
	})
}

// A reply that arrives behind its task's deletion is refused, and leaves
// neither a message nor its file.
func TestAReplyBehindItsTasksDeletion(t *testing.T) {
	filed(t, func(t *testing.T, s filing) {
		if s.bucket == nil {
			t.Skip("the deletion is slipped in while the reply's file is stored in the bucket")
		}
		s.AddWorkspace(one, 1, "one")
		task := s.task(one, "")
		s.bucket.mu.Lock()
		s.bucket.putting = func() { s.delete(task.path()) }
		s.bucket.mu.Unlock()
		code, answer := s.Call(1, http.MethodPost, task.path()+"/reply",
			`{"reply":{"text":"late","attachments":[{"filename":"b.txt","mimeType":"text/plain","data":"aGk="}]}}`)
		if code/100 == 2 {
			t.Errorf("the late reply was taken: %d %s", code, answer)
		}
		var messages int64
		s.must(s.DB().Model(&model.Message{}).Where("task_id = ?", monoflake.IDFromBase62(task.id).Int64()).Count(&messages).Error)
		if messages != 0 {
			t.Errorf("%d messages are left of a task that is gone", messages)
		}
		s.holds("after the refused reply")
	})
}
