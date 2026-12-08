// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package issuelink

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/commercial/internal/projectrepo"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/linkclass"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

const origin = "https://app.x.io"

type fakeRepo struct {
	calls []projectrepo.IssueLinkCopy
	added int
	err   error
}

func (f *fakeRepo) CopyIssueLinks(_ context.Context, c projectrepo.IssueLinkCopy) (int64, int, error) {
	f.calls = append(f.calls, c)
	return 7, f.added, f.err
}

type fakePubSub struct{ events []entity.CRUDEvent }

func (f *fakePubSub) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	f.events = append(f.events, req.Event.(entity.CRUDEvent))
	return nil, nil
}

type seq struct{ n atomic.Int64 }

func (s *seq) NextID() int64 { return 100 + s.n.Add(1) }

func newCopier(repo Repository, ps Publisher, max int) *Copier {
	return New(Params{Repository: repo, PubSub: ps, IDGen: &seq{}, Origin: origin, MaxLinksPerIssue: max,
		Now: func() time.Time { return time.Unix(9, 0).UTC() }})
}

var task = model.Task{ID: 50, UserID: 10, WorkspaceID: 20, IssueID: 30, CreatedByWorkspaceID: 21}

func TestFromMessageCopiesItsLinks(t *testing.T) {
	repo, ps := &fakeRepo{added: 2}, &fakePubSub{}
	c := newCopier(repo, ps, 5)
	doc := monoflake.ID(77).String()
	self := monoflake.ID(task.ID).String()
	text := "PR https://github.com/o/r/pull/1 and again https://github.com/o/r/pull/1, the doc " + origin + "/pano/" + doc +
		", this task " + origin + "/workspaces/w/tasks/" + self + ", another " + origin + "/workspaces/w/tasks/" + monoflake.ID(51).String() +
		", one with no id " + origin + "/workspaces/w/tasks/0, a doc with no id " + origin + "/pano/0, and ftp://x.io/f"
	card := `{"messages":[{"createSurface":{"components":[{"component":"Text","text":"see https://gitlab.com/g/p/-/issues/3"},` +
		`{"component":"Text","text":{"path":"/x"}},{"component":"Button","text":"https://x.io/no"}]}},` +
		`{"createSurface":{},"updateComponents":{"components":[{"component":"Text","text":"https://x.io/page"}]}},{}]}`
	ctx := attribution.WithAgent(entity.WithOrigin(context.Background(), entity.OriginMCP), attribution.Agent{ID: 9})
	c.FromMessage(ctx, task, model.Message{Sender: "agent", Text: text, Metadata: []byte(card), ByWorkspaceID: 22})
	if len(repo.calls) != 1 {
		t.Fatalf("calls %d", len(repo.calls))
	}
	got := repo.calls[0]
	if got.IssueID != 30 || got.Max != 5 || !got.At.Equal(time.Unix(9, 0)) {
		t.Errorf("copy %+v", got)
	}
	var kinds []string
	for _, l := range got.Links {
		kinds = append(kinds, l.Kind.String())
		if l.FromTaskID != 50 || l.AddedByUserID != 10 || l.ByWorkspaceID != 22 || l.AgentID != 9 || l.ID == 0 {
			t.Errorf("writer %+v", l)
		}
	}
	if strings.Join(kinds, ",") != "pullRequest,pano,task,task,issue,external" {
		t.Fatalf("kinds %v", kinds)
	}
	if d := got.Links[1]; d.URL != "" || d.TargetID != 77 || d.KeyHash != linkclass.KeyHash(doc) {
		t.Errorf("doc %+v", d)
	}
	if tk := got.Links[2]; tk.TargetID != 51 || tk.URL == "" {
		t.Errorf("task %+v", tk)
	}
	if tk := got.Links[3]; tk.TargetID != 0 {
		t.Errorf("a task with no id %+v", tk)
	}
	if len(ps.events) != 1 {
		t.Fatalf("events %v", ps.events)
	}
	e := ps.events[0]
	if e.Action != entity.ActionIssueLinkCopy || e.TeamID != 7 || e.ResourceID != 30 || e.ResourceType != entity.ResourceTeamIssue ||
		e.WorkspaceID != 20 || e.Actor != entity.ActorAgent || e.Origin != entity.OriginMCP {
		t.Errorf("event %+v", e)
	}
}

// The writer comes from the context when the message names none.
func TestFromMessageWriterFromTheContext(t *testing.T) {
	repo, ps := &fakeRepo{added: 1}, &fakePubSub{}
	c := newCopier(repo, ps, 0)
	ctx := attribution.WithAgent(attribution.WithWorkspace(context.Background(), 23), attribution.Agent{ID: 8})
	c.FromMessage(ctx, task, model.Message{Sender: "agent", Text: "https://github.com/o/r/pull/2"})
	if l := repo.calls[0].Links[0]; l.ByWorkspaceID != 23 || l.AgentID != 8 {
		t.Errorf("writer %+v", l)
	}
	// A human's message names no agent, and its event is the human's, on
	// the API.
	c.FromMessage(ctx, task, model.Message{Sender: "human", Text: "https://github.com/o/r/pull/3"})
	if l := repo.calls[1].Links[0]; l.AgentID != 0 {
		t.Errorf("a human's message put down to agent %d", l.AgentID)
	}
	if e := ps.events[1]; e.Actor != entity.ActorHuman || e.Origin != entity.OriginAPI {
		t.Errorf("event %+v", e)
	}
}

// A relative link is resolved against the server's origin, as the Links
// panel resolves it; with no origin it is left out.
func TestRelativeLinksResolveAgainstTheOrigin(t *testing.T) {
	repo := &fakeRepo{}
	doc := monoflake.ID(77).String()
	newCopier(repo, nil, 0).FromMessage(context.Background(), task, model.Message{Text: "[spec](/pano/" + doc + ")"})
	if len(repo.calls) != 1 || len(repo.calls[0].Links) != 1 || repo.calls[0].Links[0].TargetID != 77 {
		t.Fatalf("copied %+v", repo.calls)
	}
	none := New(Params{Repository: repo, IDGen: &seq{}})
	none.FromMessage(context.Background(), task, model.Message{Text: "[spec](/pano/" + doc + ")"})
	if len(repo.calls) != 1 {
		t.Errorf("copied with no origin %+v", repo.calls[1:])
	}
}

func TestFromBodyCopiesItsLinks(t *testing.T) {
	repo := &fakeRepo{}
	c := newCopier(repo, nil, 0)
	tk := task
	tk.Body = "fix https://github.com/o/r/issues/4 with a title " + strings.Repeat("é", 300)
	c.FromBody(context.Background(), tk)
	if l := repo.calls[0].Links[0]; l.ByWorkspaceID != 21 || l.AgentID != 0 || l.Kind != projectmodel.LinkKindIssue {
		t.Errorf("link %+v", l)
	}
	// Nothing added publishes nothing; no publisher is no event either.
	repo.added = 1
	c.FromBody(context.Background(), tk)
}

func TestNothingToCopy(t *testing.T) {
	repo, ps := &fakeRepo{}, &fakePubSub{}
	c := newCopier(repo, ps, 0)
	var none *Copier
	none.FromMessage(context.Background(), task, model.Message{Text: "https://github.com/o/r/pull/1"})
	none.FromBody(context.Background(), task)
	off := task
	off.IssueID = 0
	c.FromMessage(context.Background(), off, model.Message{Text: "https://github.com/o/r/pull/1"})
	c.FromBody(context.Background(), off)
	// No link in it.
	c.FromMessage(context.Background(), task, model.Message{Text: "no links"})
	if len(repo.calls) != 0 || len(ps.events) != 0 {
		t.Errorf("calls %v, events %v", repo.calls, ps.events)
	}
}

func TestACopyThatFailsIsLogged(t *testing.T) {
	repo, ps := &fakeRepo{added: 1, err: errors.New("down")}, &fakePubSub{}
	newCopier(repo, ps, 0).FromMessage(context.Background(), task, model.Message{Text: "https://github.com/o/r/pull/1"})
	if len(repo.calls) != 1 || len(ps.events) != 0 {
		t.Errorf("calls %d, events %d", len(repo.calls), len(ps.events))
	}
}

// At most msglinks.MaxURLs links a message, its card's included.
func TestLinksAreCapped(t *testing.T) {
	repo := &fakeRepo{}
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString(" https://x.io/a/" + strings.Repeat("a", i+1))
	}
	card := `{"messages":[{"createSurface":{"components":[{"component":"Text","text":"` + strings.ReplaceAll(b.String(), "/a/", "/b/") + `"}]}}]}`
	newCopier(repo, nil, 0).FromMessage(context.Background(), task, model.Message{Text: b.String(), Metadata: []byte(card)})
	if n := len(repo.calls[0].Links); n != 50 {
		t.Errorf("%d links", n)
	}
}

func TestLinkRefusesWhatCannotBeStored(t *testing.T) {
	c := newCopier(&fakeRepo{}, nil, 0)
	for _, u := range []string{"ftp://x.io/f", "https://x.io/" + strings.Repeat("a", linkclass.MaxURL)} {
		if _, ok := c.link(task, u); ok {
			t.Errorf("%.30s stored", u)
		}
	}
}

// The clock defaults to UTC.
func TestNewDefaultsTheClock(t *testing.T) {
	if c := New(Params{}); c.now().Location() != time.UTC {
		t.Error("not UTC")
	}
}

func TestCut(t *testing.T) {
	if got := cut(strings.Repeat("é", 300)); len([]rune(got)) != maxTitle {
		t.Errorf("cut to %d", len([]rune(got)))
	}
	if cut("ab") != "ab" {
		t.Error("a short title changed")
	}
}

func TestCardTexts(t *testing.T) {
	for name, c := range map[string]struct {
		in   string
		want string
	}{
		"none":            {"", ""},
		"not JSON":        {"{", ""},
		"no card":         {`{"x":1}`, ""},
		"create":          {`{"messages":[{"createSurface":{"components":[{"component":"Text","text":"a"}]}}]}`, "a"},
		"update":          {`{"messages":[{"updateComponents":{"components":[{"component":"Text","text":"b"}]}}]}`, "b"},
		"create wins":     {`{"messages":[{"createSurface":{"components":[]},"updateComponents":{"components":[{"component":"Text","text":"b"}]}}]}`, ""},
		"a bound value":   {`{"messages":[{"createSurface":{"components":[{"component":"Text","text":{"path":"/a"}}]}}]}`, ""},
		"not a Text part": {`{"messages":[{"createSurface":{"components":[{"component":"Image","text":"c"}]}}]}`, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := strings.Join(CardTexts([]byte(c.in)), "|"); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

type conn struct{ db *gorm.DB }

func (c conn) Conn(context.Context) *gorm.DB { return c.db }
func (c conn) Close(context.Context)         {}

// A task on no issue costs no statement, whatever its messages hold; one on
// an issue does.
func TestATaskOnNoIssueSendsNoStatement(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+filepath.Join(t.TempDir(), "l.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	var sent int
	count := func(*gorm.DB) { sent++ }
	cb := db.Callback()
	for _, err := range []error{
		cb.Create().Before("gorm:create").Register("count", count),
		cb.Query().Before("gorm:query").Register("count", count),
		cb.Update().Before("gorm:update").Register("count", count),
		cb.Delete().Before("gorm:delete").Register("count", count),
		cb.Row().Before("gorm:row").Register("count", count),
		cb.Raw().Before("gorm:raw").Register("count", count),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	c := newCopier(newRepo(conn{db}), &fakePubSub{}, 9)
	off := task
	off.IssueID = 0
	off.Body = "https://github.com/o/r/pull/1"
	m := model.Message{Text: off.Body, Metadata: []byte(`{"messages":[{"createSurface":{"components":[{"component":"Text","text":"https://x.io"}]}}]}`)}
	c.FromMessage(context.Background(), off, m)
	c.FromBody(context.Background(), off)
	if sent != 0 {
		t.Fatalf("a task on no issue sent %d statements", sent)
	}
	// On an issue, it reads it (and fails here: there is no table).
	c.FromMessage(context.Background(), task, m)
	if sent == 0 {
		t.Error("a task on an issue sent no statement")
	}
}
