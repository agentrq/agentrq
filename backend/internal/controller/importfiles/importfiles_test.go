// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package importfiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/linkedfile"
)

const link = "https://files.example.com/a?key=secret"

// fake is every party of a Fetcher: the queue, the old server and the account.
type fake struct {
	base.Repository
	mu     sync.Mutex
	queue  []model.AccountImportFile
	size   int64
	broken map[string]error
	// isIn is whether a file that is postponed is no longer waiting, and over
	// are the jobs nobody ended.
	isIn bool
	over []int64

	data   []byte
	getErr error
	addErr error
	during func()

	wrote  []string
	added  []string
	forgot int
}

func (f *fake) ClaimAccountImportFile(context.Context, time.Time, time.Time) (model.AccountImportFile, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.queue) == 0 || f.broken["claim"] != nil {
		return model.AccountImportFile{}, false, f.broken["claim"]
	}
	m := f.queue[0]
	f.queue = f.queue[1:]
	return m, true, nil
}

func (f *fake) note(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wrote = append(f.wrote, fmt.Sprintf(format, args...))
}

func (f *fake) PostponeAccountImportFile(_ context.Context, m model.AccountImportFile, spent int, due time.Time) (bool, error) {
	f.note("postponed %d/%d, spent %d, for %s", m.ID, m.Attempts, spent, time.Until(due).Round(time.Minute))
	return !f.isIn, f.broken["postpone"]
}

func (f *fake) HostGaveNoAnswer(_ context.Context, m model.AccountImportFile, spent int, due time.Time, reason string, _ time.Time) error {
	f.note("all of %s: spent %d, for %s %s", m.Host, spent, time.Until(due).Round(time.Minute), reason)
	return f.broken["host"]
}

func (f *fake) ImportsWithFilesOver(context.Context) ([]int64, error) {
	return f.over, f.broken["over"]
}

func (f *fake) FailAccountImportFile(_ context.Context, m model.AccountImportFile, reason string, _ time.Time) (bool, error) {
	f.note("failed %d/%d: %s", m.ID, m.Attempts, reason)
	return true, f.broken["fail"]
}

func (f *fake) AccountImportFilesSize(context.Context, int64, time.Time) (int64, error) {
	return f.size, f.broken["size"]
}

func (f *fake) EndAccountImportFiles(context.Context, int64, time.Time) (model.AccountImportJob, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return model.AccountImportJob{UserID: 1, ByUserID: 2}, len(f.queue) == 0, f.broken["end"]
}

func (f *fake) CountAccountImportFiles(context.Context, int64) ([]model.AccountImportFileCount, error) {
	return []model.AccountImportFileCount{{Status: model.AccountImportFileDone, Files: 3}, {Status: model.AccountImportFileFailed, Reason: "gone", Files: 2}, {Status: model.AccountImportFileWaiting, Files: 1}}, f.broken["count"]
}

func (f *fake) ForgetFailedImportFiles(context.Context, time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.forgot++
	return f.broken["forget"]
}

func (f *fake) Get(_ context.Context, _ linkedfile.Hosts, l string, most int64) ([]byte, error) {
	if l != link || most == 0 {
		return nil, errors.New("asked for something else")
	}
	if f.during != nil {
		f.during()
	}
	return f.data, f.getErr
}

// adder is the crud controller's side of f: its method has the name of the
// repository's.
type adder struct{ *fake }

func (f adder) AddImportedFile(_ context.Context, file entity.AccountImportFile, data []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.addErr == nil {
		f.added = append(f.added, fmt.Sprintf("%d: %s", file.ID, data))
	}
	return f.addErr
}

func fetcher(f *fake) *Fetcher {
	return New(Params{Repository: f, Adder: adder{f}, Getter: f, Closed: func(id int64) bool { return id == 66 }})
}

// logs are the lines written meanwhile.
func logs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var out bytes.Buffer
	before := zlog.Logger
	zlog.Logger = zerolog.New(zerolog.SyncWriter(&out))
	t.Cleanup(func() { zlog.Logger = before })
	return &out
}

func file(attempts int) model.AccountImportFile {
	return model.AccountImportFile{ID: 5, UserID: 1, JobID: 7, TaskID: 3, Link: link, Host: "files.example.com", Name: "a.png", Attempts: attempts}
}

func TestFetch(t *testing.T) {
	before := entity.AccountImportFilesMaxMB
	entity.AccountImportFilesMaxMB = 1
	t.Cleanup(func() { entity.AccountImportFilesMaxMB = before })
	with := func(set func(*model.AccountImportFile)) model.AccountImportFile {
		f := file(1)
		set(&f)
		return f
	}
	again := &linkedfile.Error{Reason: linkedfile.Refused}
	silent := &linkedfile.Error{Reason: linkedfile.Unreachable, NoAnswer: true}
	for name, c := range map[string]*struct {
		fake
		file model.AccountImportFile
		want string
	}{
		"in":                           {file: file(1)},
		"in, of the size it says":      {file: with(func(f *model.AccountImportFile) { f.Size = 2 })},
		"of another size":              {file: with(func(f *model.AccountImportFile) { f.Size = 3 }), want: "postponed 5/1, spent 1, for 1m0s"},
		"the second try":               {file: file(2), fake: fake{getErr: again}, want: "postponed 5/2, spent 2, for 10m0s"},
		"the fourth":                   {file: file(4), fake: fake{getErr: again}, want: "postponed 5/4, spent 4, for 6h0m0s"},
		"the last":                     {file: file(5), fake: fake{getErr: again}, want: "failed 5/5: refused"},
		"each try ended its server":    {file: file(6), want: "failed 5/6: failed"},
		"gone there":                   {file: file(1), fake: fake{getErr: &linkedfile.Error{Reason: linkedfile.NotFound, Final: true}}, want: "failed 5/1: not_found"},
		"a closed account":             {file: with(func(f *model.AccountImportFile) { f.UserID = 66 }), want: "failed 5/1: gone"},
		"one that says it is large":    {file: with(func(f *model.AccountImportFile) { f.Size = 5 << 20 }), want: "failed 5/1: too_large"},
		"a day's limit":                {file: file(1), fake: fake{size: 1 << 20}, want: "failed 5/1: day_limit"},
		"past it by what it says":      {file: with(func(f *model.AccountImportFile) { f.Size = 2 }), fake: fake{size: 1<<20 - 1}, want: "failed 5/1: day_limit"},
		"past it by what it is":        {file: file(1), fake: fake{size: 1<<20 - 1}, want: "failed 5/1: day_limit"},
		"its task is gone":             {file: file(1), fake: fake{addErr: base.ErrNotFound}, want: "failed 5/1: gone"},
		"its doc has one":              {file: file(1), fake: fake{addErr: base.ErrImportFileHere}, want: "failed 5/1: not_taken"},
		"another server has it":        {file: file(1), fake: fake{addErr: base.ErrImportFileTaken}, want: "nothing"},
		"a store that is away":         {file: file(1), fake: fake{addErr: errors.New("away")}, want: "postponed 5/1, spent 1, for 1m0s"},
		"a database that is":           {file: file(1), fake: fake{broken: map[string]error{"size": errors.New("away")}}, want: "postponed 5/1, spent 1, for 1m0s"},
		"and cannot postpone":          {file: file(1), fake: fake{getErr: again, broken: map[string]error{"postpone": errors.New("away")}}, want: "postponed 5/1, spent 1, for 1m0s"},
		"no answer":                    {file: file(1), fake: fake{getErr: silent}, want: "postponed 5/1, spent 1, for 1m0s; all of files.example.com: spent 1, for 1m0s "},
		"no answer to the last":        {file: file(5), fake: fake{getErr: silent}, want: "failed 5/5: unreachable; all of files.example.com: spent 0, for 0s unreachable"},
		"nor postpone its host's":      {file: file(1), fake: fake{getErr: silent, broken: map[string]error{"host": errors.New("away")}}, want: "postponed 5/1, spent 1, for 1m0s; all of files.example.com: spent 1, for 1m0s "},
		"nor give it up":               {file: file(5), fake: fake{getErr: again, broken: map[string]error{"fail": errors.New("away")}}, want: "failed 5/5: refused"},
		"nor count the import's files": {file: file(1), fake: fake{broken: map[string]error{"count": errors.New("away")}}},
		"nor end the import's files":   {file: file(1), fake: fake{broken: map[string]error{"end": errors.New("away")}}},
	} {
		t.Run(name, func(t *testing.T) {
			out := logs(t)
			f := &c.fake
			f.queue, f.data = []model.AccountImportFile{c.file}, []byte("hi")
			if !fetcher(f).next(context.Background()) {
				t.Error("found nothing to do")
			}
			wrote := strings.Join(f.wrote, "; ")
			switch {
			case c.want == "" && (len(f.added) != 1 || f.added[0] != "5: hi" || wrote != ""):
				t.Errorf("added %q, wrote %q", f.added, wrote)
			case c.want != "" && (len(f.added) != 0 || wrote != strings.TrimPrefix(c.want, "nothing")):
				t.Errorf("added %q, wrote %q, want %q", f.added, wrote, c.want)
			}
			if l := out.String(); strings.Contains(l, "secret") || strings.Contains(l, "a.png") {
				t.Errorf("logged %s", l)
			}
			ended := c.want == "" || strings.HasPrefix(c.want, "failed")
			if audited := strings.Contains(out.String(), "account.import_file.add"); audited != (ended && f.broken == nil) {
				t.Errorf("audited %v: %s", audited, out)
			}
		})
	}
}

func TestFetch_AStopIsNoneOfItsTries(t *testing.T) {
	logs(t)
	ctx, stop := context.WithCancel(context.Background())
	f := &fake{queue: []model.AccountImportFile{file(2)}, getErr: context.Canceled, during: stop}
	c := fetcher(f)
	c.next(ctx)
	if len(f.wrote) != 1 || f.wrote[0] != "postponed 5/2, spent 1, for 0s" {
		t.Errorf("wrote %q", f.wrote)
	}
	if c.next(ctx) {
		t.Error("went on after a stop")
	}
}

// The database took it, but its answer was lost: the file is in, and may have
// been the last.
func TestFetch_AFileThatIsInAfterAll(t *testing.T) {
	out := logs(t)
	f := &fake{queue: []model.AccountImportFile{file(1)}, addErr: errors.New("commit"), isIn: true}
	fetcher(f).next(context.Background())
	if !strings.Contains(out.String(), "account.import_file.add") {
		t.Errorf("nobody ended its import: %s", out)
	}
}

func TestForget_EndsWhatNobodyDid(t *testing.T) {
	out := logs(t)
	f := &fake{over: []int64{7, 8}}
	fetcher(f).forget(context.Background())
	if n := strings.Count(out.String(), "account.import_file.add"); n != 2 {
		t.Errorf("ended %d of 2: %s", n, out)
	}
	fetcher(&fake{broken: map[string]error{"over": errors.New("away")}}).forget(context.Background())
	if !strings.Contains(out.String(), "failed to look") {
		t.Errorf("logged %s", out)
	}
}

func TestNext_NothingToDo(t *testing.T) {
	out := logs(t)
	if fetcher(&fake{}).next(context.Background()) || out.Len() != 0 {
		t.Errorf("did something: %s", out)
	}
	if fetcher(&fake{broken: map[string]error{"claim": errors.New("away")}}).next(context.Background()) || !strings.Contains(out.String(), "away") {
		t.Errorf("a database that is away: %s", out)
	}
}

func TestRun(t *testing.T) {
	out := logs(t)
	wait, every := tick, forgetEvery
	tick, forgetEvery = time.Millisecond, time.Millisecond
	t.Cleanup(func() { tick, forgetEvery = wait, every })
	ctx, stop := context.WithCancel(context.Background())
	f := &fake{data: []byte("hi"), broken: map[string]error{"forget": errors.New("away")}}
	for range 5 {
		f.queue = append(f.queue, file(1))
	}
	done := make(chan struct{})
	go func() {
		fetcher(f).Run(ctx)
		close(done)
	}()
	for {
		f.mu.Lock()
		ready := len(f.added) == 5 && f.forgot > 1
		f.mu.Unlock()
		if ready {
			break
		}
		time.Sleep(time.Millisecond)
	}
	stop()
	<-done
	if !strings.Contains(out.String(), "failed to forget") {
		t.Errorf("logged %s", out)
	}
}
