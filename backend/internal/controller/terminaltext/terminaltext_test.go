// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package terminaltext

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
)

const (
	owner, other      = int64(3), int64(4)
	laptop, workspace = int64(11), int64(70)
)

// fakeRepo knows the owner's sessions and machines.
type fakeRepo struct {
	base.Repository
	mu       sync.Mutex
	sessions map[int64]model.Session
	machines map[int64]model.Machine
	fails    error
}

func (r *fakeRepo) GetSession(_ context.Context, id, userID int64) (model.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fails != nil {
		return model.Session{}, r.fails
	}
	s, ok := r.sessions[id]
	if !ok || s.UserID != userID {
		return model.Session{}, base.ErrNotFound
	}
	return s, nil
}

func (r *fakeRepo) GetMachine(_ context.Context, id, userID int64) (model.Machine, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.machines[id]
	if !ok || m.UserID != userID {
		return model.Machine{}, base.ErrNotFound
	}
	return m, nil
}

func (r *fakeRepo) set(change func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change()
}

func (r *fakeRepo) session(id int64, status string) {
	r.set(func() {
		r.sessions[id] = model.Session{ID: id, UserID: owner, MachineID: laptop, WorkspaceID: workspace, Status: status, Kind: "claude-code", Asking: true}
	})
}

func newStore(t *testing.T, p Params) (*Store, *fakeRepo) {
	t.Helper()
	repo := &fakeRepo{sessions: map[int64]model.Session{}, machines: map[int64]model.Machine{
		laptop: {ID: laptop, UserID: owner, Enabled: true},
	}}
	repo.session(500, "running")
	p.Repo = repo
	s := New(p)
	t.Cleanup(s.Close)
	return s, repo
}

func (s *Store) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.held)
}

func waitFor(t *testing.T, ok func() bool, what string) {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal(what)
		}
	}
}

func TestAQuestionIsReadByItsOwnerAloneUntilAnswered(t *testing.T) {
	s, _ := newStore(t, Params{})
	ctx := t.Context()
	s.Asking(ctx, owner, laptop, 500, "Do you want to proceed?\n❯ 1. Yes\x1b\x07\t2. No")

	got := s.OfWorkspace(ctx, owner, owner, workspace, 0)
	if got.QuestionSessionID != 500 || got.Question != "Do you want to proceed?\n❯ 1. Yes 2. No" {
		t.Errorf("question = %d %q", got.QuestionSessionID, got.Question)
	}
	if got := s.OfWorkspace(ctx, other, other, workspace, 0); got.Question != "" {
		t.Errorf("another person read %q", got.Question)
	}
	if got := s.OfWorkspace(ctx, owner, owner, workspace+1, 0); got.Question != "" {
		t.Errorf("another workspace read %q", got.Question)
	}
	// Somebody else's read leaves the owner's text there.
	if s.OfWorkspace(ctx, owner, owner, workspace, 0).Question == "" {
		t.Error("the text went")
	}

	s.Answered(laptop+1, 500) // another machine answers for nobody
	if s.count() != 1 {
		t.Fatal("another machine cleared the question")
	}
	s.Asking(ctx, owner, laptop, 500, "")
	if s.count() != 0 {
		t.Error("an answered question is still held")
	}
}

func TestOnlyAnAgentSessionOfThatMachineIsKept(t *testing.T) {
	s, repo := newStore(t, Params{})
	ctx := t.Context()
	repo.session(501, "exited")
	repo.set(func() {
		repo.sessions[502] = model.Session{ID: 502, UserID: owner, MachineID: laptop, WorkspaceID: workspace, Status: "running", Kind: model.SessionKindACPLogin}
		repo.sessions[503] = model.Session{ID: 503, UserID: owner, MachineID: laptop, Status: "running"}
	})
	for _, c := range []struct{ user, machine, session int64 }{
		{other, laptop, 500}, {owner, laptop + 1, 500}, {owner, laptop, 502}, {owner, laptop, 503}, {owner, laptop, 999},
	} {
		s.Asking(ctx, c.user, c.machine, c.session, "q?")
		s.Screen(ctx, c.user, c.machine, c.session, "bye")
	}
	s.Asking(ctx, owner, laptop, 501, "q?") // ended: nothing to answer
	s.Screen(ctx, owner, laptop, 500, "\x1b\n\n")
	if s.count() != 0 {
		t.Errorf("held %d", s.count())
	}
}

func TestTheLastScreenIsKeptAnHourAndFiveAtMost(t *testing.T) {
	s, repo := newStore(t, Params{})
	ctx := t.Context()
	now := time.Now()
	s.now = func() time.Time { return now }
	s.Asking(ctx, owner, laptop, 500, "q?")
	for id := int64(500); id < 507; id++ {
		repo.session(id, "exited")
		now = now.Add(time.Minute)
		s.Screen(ctx, owner, laptop, id, "screen "+time.Duration(id).String())
	}
	if s.count() != screensPerAccount {
		t.Errorf("held %d screens", s.count())
	}
	got := s.OfWorkspace(ctx, owner, owner, workspace, 0)
	if got.ScreenSessionID != 506 || got.Screen != "screen 506ns" || got.Question != "" || !got.ScreenAt.Equal(now) {
		t.Errorf("got %+v", got)
	}
	now = now.Add(KeepScreen)
	if got := s.OfWorkspace(ctx, owner, owner, workspace, 0); got.Screen != "" || s.count() != 0 {
		t.Errorf("after an hour: %q, held %d", got.Screen, s.count())
	}
}

func TestTheTextIsCutWhateverADaemonSends(t *testing.T) {
	long := strings.Repeat("x\n", 100) + "END"
	if got := clean(long, 3, 100); got != "x\nx\nEND" {
		t.Errorf("end = %q", got)
	}
	if got := clean("ééé", 9, 3); got != "é" {
		t.Errorf("bytes = %q", got)
	}
	if got := clean("abcdef", 9, 3); got != "def" {
		t.Errorf("bytes from the end = %q", got)
	}
}

// Losing the right to open the terminal, the machine going or being switched
// off: the text goes, question and screen alike.
func TestTheTextGoesWithTheRightToOpenTheTerminal(t *testing.T) {
	cases := map[string]func(r *fakeRepo, allowed *error){
		"refused":          func(_ *fakeRepo, a *error) { *a = authz.ErrForbidden },
		"account gone":     func(_ *fakeRepo, a *error) { *a = base.ErrNotFound },
		"machine removed":  func(r *fakeRepo, _ *error) { delete(r.machines, laptop) },
		"machine disabled": func(r *fakeRepo, _ *error) { r.machines[laptop] = model.Machine{ID: laptop, UserID: owner} },
	}
	for name, lose := range cases {
		for _, how := range []string{"read", "recheck"} {
			var mu sync.Mutex
			var answer error
			p := Params{Allowed: func(_ context.Context, _, u, w, m int64) error {
				mu.Lock()
				defer mu.Unlock()
				if u != owner || w != workspace || m != laptop {
					t.Errorf("asked about %d %d %d", u, w, m)
				}
				return answer
			}}
			if how == "recheck" {
				p.Every = 2 * time.Millisecond
			}
			s, repo := newStore(t, p)
			s.Asking(t.Context(), owner, laptop, 500, "q?")
			if s.OfWorkspace(t.Context(), owner, owner, workspace, 0).Question != "q?" {
				t.Fatalf("%s: not readable to begin with", name)
			}
			mu.Lock()
			repo.set(func() { lose(repo, &answer) })
			mu.Unlock()
			if how == "read" {
				if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Question != "" || s.count() != 0 {
					t.Errorf("%s: read %q, held %d", name, got.Question, s.count())
				}
				continue
			}
			waitFor(t, func() bool { return s.count() == 0 }, name+": the recheck kept the text")
		}
	}
}

// An ended session's row is removed, and its screen is read all the same; a
// question it left is not.
func TestAnEndedSessionsRowIsNotNeededForItsScreen(t *testing.T) {
	s, repo := newStore(t, Params{})
	s.Screen(t.Context(), owner, laptop, 500, "bye")
	repo.session(501, "running")
	s.Asking(t.Context(), owner, laptop, 501, "q?")
	repo.set(func() { delete(repo.sessions, 500); delete(repo.sessions, 501) })
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Screen != "bye" || got.Question != "" {
		t.Errorf("got %+v", got)
	}
}

// An add-on or a database that does not answer shows nothing and drops nothing.
func TestNoAnswerShowsNothingAndKeepsTheText(t *testing.T) {
	var mu sync.Mutex
	var answer error
	s, repo := newStore(t, Params{Every: 2 * time.Millisecond, Allowed: func(context.Context, int64, int64, int64, int64) error {
		mu.Lock()
		defer mu.Unlock()
		return answer
	}})
	s.Asking(t.Context(), owner, laptop, 500, "q?")
	say := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		answer = err
	}
	say(authz.ErrUnavailable)
	time.Sleep(10 * time.Millisecond)
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Question != "" || s.count() != 1 {
		t.Errorf("add-on down: read %q, held %d", got.Question, s.count())
	}
	say(nil)
	repo.set(func() { repo.fails = errors.New("database is down") })
	time.Sleep(10 * time.Millisecond)
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Question != "" || s.count() != 1 {
		t.Errorf("database down: read %q, held %d", got.Question, s.count())
	}
}

// A session that ended without a report of it loses its question at the next
// look, and keeps its screen.
func TestAnEndedSessionLosesItsQuestion(t *testing.T) {
	s, repo := newStore(t, Params{Every: 2 * time.Millisecond})
	s.Asking(t.Context(), owner, laptop, 500, "q?")
	repo.session(500, "exited")
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Question != "" {
		t.Errorf("read %q of an ended session", got.Question)
	}
	waitFor(t, func() bool { return s.count() == 0 }, "an ended session kept its question")
}

func TestAPersonKeptOutAndARemovedMachineDropAtOnce(t *testing.T) {
	out := make(chan struct{})
	s, _ := newStore(t, Params{KeptOut: func(context.Context, int64) <-chan struct{} { return out }})
	s.Asking(t.Context(), owner, laptop, 500, "q?")
	close(out)
	waitFor(t, func() bool { return s.count() == 0 }, "a person kept out kept their text")

	s, _ = newStore(t, Params{})
	s.Screen(t.Context(), owner, laptop, 500, "bye")
	s.DropMachine(laptop + 1)
	if s.count() != 1 {
		t.Fatal("another machine's removal dropped it")
	}
	s.DropMachine(laptop)
	if s.count() != 0 {
		t.Error("a removed machine kept its text")
	}
}

func TestAClosedOrAbsentStoreHoldsNothing(t *testing.T) {
	s, _ := newStore(t, Params{})
	s.Close()
	s.Asking(t.Context(), owner, laptop, 500, "q?")
	if s.count() != 0 {
		t.Error("a closed store took a text")
	}
	var none *Store
	none.Asking(t.Context(), owner, laptop, 500, "q?")
	none.Screen(t.Context(), owner, laptop, 500, "bye")
	none.Answered(laptop, 500)
	none.DropMachine(laptop)
	none.Close()
	if none.OfWorkspace(t.Context(), owner, owner, workspace, 0).Question != "" {
		t.Error("a nil store answered")
	}
}

// A screen with no question, and one that goes while it is being asked about.
func TestAnotherAccountsScreensAndAGoneOneAreLeftAlone(t *testing.T) {
	s, _ := newStore(t, Params{})
	s.Screen(t.Context(), owner, laptop, 500, "bye")
	s.mu.Lock()
	s.capScreensLocked(other)
	s.mu.Unlock()
	s.recheck(t.Context(), 999)
	if s.count() != 1 {
		t.Errorf("held %d", s.count())
	}
}

// With two agents asking, the newest session's question is read, and a
// machine's read holds only its own.
func TestOfTwoAskingTheNewestIsReadAndAMachinesOwn(t *testing.T) {
	s, repo := newStore(t, Params{})
	const server = laptop + 1
	repo.set(func() {
		repo.machines[server] = model.Machine{ID: server, UserID: owner, Enabled: true}
		repo.sessions[501] = model.Session{ID: 501, UserID: owner, MachineID: server, WorkspaceID: workspace, Status: "running", Asking: true}
	})
	s.Asking(t.Context(), owner, server, 501, "newer?")
	s.Asking(t.Context(), owner, laptop, 500, "older?")
	for range 20 {
		if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.QuestionSessionID != 501 || got.Question != "newer?" {
			t.Fatalf("read %d %q", got.QuestionSessionID, got.Question)
		}
	}
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, laptop); got.Question != "older?" {
		t.Errorf("the laptop's = %q", got.Question)
	}
}

// A machine that is no longer connected here may have moved to another server:
// its question is that one's to show. A last screen is history, and stays.
func TestADisconnectedMachinesQuestionIsForgotten(t *testing.T) {
	s, repo := newStore(t, Params{})
	repo.session(501, "running")
	s.Asking(t.Context(), owner, laptop, 500, "q?")
	s.Screen(t.Context(), owner, laptop, 501, "bye")

	s.Disconnected(laptop + 1)
	if s.OfWorkspace(t.Context(), owner, owner, workspace, 0).Question == "" {
		t.Fatal("another machine's end forgot the question")
	}
	s.Disconnected(laptop)
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Question != "" || got.Screen != "bye" {
		t.Errorf("after the connection ended: question %q, screen %q", got.Question, got.Screen)
	}
	var none *Store
	none.Disconnected(laptop)
}

// A question answered through another server is one this server still holds:
// the session's row says it no longer waits.
func TestAQuestionTheRowNoLongerSaysIsNotRead(t *testing.T) {
	s, repo := newStore(t, Params{})
	s.Asking(t.Context(), owner, laptop, 500, "q?")
	repo.set(func() {
		row := repo.sessions[500]
		row.Asking = false
		repo.sessions[500] = row
	})
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Question != "" {
		t.Errorf("question = %q", got.Question)
	}
}

// Someone working on the account is asked about as themselves, and a no to
// them forgets nothing the account may read.
func TestOfWorkspaceAsksAboutTheReader(t *testing.T) {
	var asked [][2]int64
	s, repo := newStore(t, Params{Allowed: func(_ context.Context, person, account, _, _ int64) error {
		asked = append(asked, [2]int64{person, account})
		if person != account {
			return authz.ErrForbidden
		}
		return nil
	}})
	repo.session(501, "running")
	s.Asking(t.Context(), owner, laptop, 501, "q?")
	if got := s.OfWorkspace(t.Context(), other, owner, workspace, 0); got.Question != "" {
		t.Errorf("read %q", got.Question)
	}
	if got := s.OfWorkspace(t.Context(), owner, owner, workspace, 0); got.Question != "q?" {
		t.Errorf("forgotten: %q", got.Question)
	}
	if len(asked) < 2 || asked[len(asked)-2] != [2]int64{other, owner} {
		t.Errorf("asked about %v", asked)
	}
}
