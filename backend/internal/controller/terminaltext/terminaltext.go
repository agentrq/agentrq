// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package terminaltext keeps what agents' terminals showed, the question
// waiting on one and the last screen of one that stopped, and says who may
// read it: whoever may open that terminal.
//
// The text can hold anything the agent printed, a secret too. It is kept in
// this process's memory and nowhere else: never a database, a log, an event,
// a message or an email.
package terminaltext

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// What is taken of a text, whatever a daemon sends.
const (
	questionLines, questionBytes = 20, 2 << 10
	screenLines, screenBytes     = 50, 8 << 10
)

// KeepScreen is how long a stopped session's last screen is kept, and
// screensPerAccount how many of one account.
const (
	KeepScreen        = time.Hour
	screensPerAccount = 5
)

// kindACPLogin is model.SessionKindACPLogin: a sign-in shows its address and
// code to its own dialog only.
const kindACPLogin = "acp-login"

// recheckEvery is how often held text is asked about again, as an open
// terminal is.
const recheckEvery = 30 * time.Second

// Params are what a [Store] asks.
type Params struct {
	Repo base.Repository
	// Allowed asks what opening the terminal is asked; authz.ErrUnavailable
	// when it cannot be answered. Nil without an add-on that decides.
	Allowed func(ctx context.Context, personID, accountID, workspaceID, machineID int64) error
	// KeptOut closes its channel once a person may no longer be here. Optional.
	KeptOut func(ctx context.Context, userID int64) <-chan struct{}
	// Every overrides recheckEvery, for tests.
	Every time.Duration
}

// Store holds the texts. A nil one holds none.
type Store struct {
	p   Params
	now func() time.Time

	mu     sync.Mutex
	held   map[int64]*held // by session
	closed bool
}

// held is one session's text.
type held struct {
	userID, workspaceID, machineID int64
	question, screen               string
	screenAt                       time.Time
	stop                           context.CancelFunc
}

// New makes a store.
func New(p Params) *Store {
	if p.Every <= 0 {
		p.Every = recheckEvery
	}
	return &Store{p: p, now: time.Now, held: map[int64]*held{}}
}

// Asking records the question a session's agentrqd says is waiting, or with no
// text that none is. A session that is not this machine's is ignored.
func (s *Store) Asking(ctx context.Context, userID, machineID, sessionID int64, question string) {
	if s == nil {
		return
	}
	question = clean(question, questionLines, questionBytes)
	if question == "" {
		s.Answered(machineID, sessionID)
		return
	}
	workspaceID, status, ok := s.session(ctx, userID, machineID, sessionID)
	if !ok || machine.SessionTerminal(status) {
		return
	}
	s.put(userID, workspaceID, machineID, sessionID, func(h *held) { h.question = question })
}

// Screen records what a session's terminal showed last.
func (s *Store) Screen(ctx context.Context, userID, machineID, sessionID int64, text string) {
	if s == nil {
		return
	}
	text = clean(text, screenLines, screenBytes)
	if text == "" {
		return
	}
	workspaceID, _, ok := s.session(ctx, userID, machineID, sessionID)
	if !ok {
		return
	}
	s.put(userID, workspaceID, machineID, sessionID, func(h *held) {
		h.question, h.screen, h.screenAt = "", text, s.now()
		s.capScreensLocked(userID)
	})
}

// Answered forgets a session's question: answered, or its session ended.
func (s *Store) Answered(machineID, sessionID int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.held[sessionID]; ok && h.machineID == machineID {
		h.question = ""
		s.tidyLocked(sessionID)
	}
}

// DropMachine forgets everything from a machine that was removed or disabled.
func (s *Store) DropMachine(machineID int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, h := range s.held {
		if h.machineID == machineID {
			s.dropLocked(id)
		}
	}
}

// Disconnected forgets the questions of a machine whose connection here ended:
// it may be connected to another server now, which shows what it asks. A
// daemon back on this one says so again.
func (s *Store) Disconnected(machineID int64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, h := range s.held {
		if h.machineID == machineID {
			h.question = ""
			s.tidyLocked(id)
		}
	}
}

// Close forgets everything.
func (s *Store) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	for id := range s.held {
		s.dropLocked(id)
	}
}

// OfWorkspace is what personID, working on the account userID, may read of a workspace's terminals: the newest
// session's waiting question, and the newest last screen; of one machine's
// terminals alone unless machineID is zero. Only what this server holds: the
// server with the machine's connection.
func (s *Store) OfWorkspace(ctx context.Context, personID, userID, workspaceID, machineID int64) entity.TerminalText {
	var out entity.TerminalText
	if s == nil {
		return out
	}
	s.mu.Lock()
	mine := map[int64]held{}
	for id := range s.held {
		s.expireLocked(id)
		if h, ok := s.held[id]; ok && h.userID == userID && h.workspaceID == workspaceID && (machineID == 0 || h.machineID == machineID) {
			mine[id] = *h
		}
	}
	s.mu.Unlock()

	for id, h := range mine {
		live, err := s.may(ctx, id, h, personID)
		if err != nil {
			// A no to someone else working on the account is no reason to
			// forget what the account may still read.
			if !errors.Is(err, authz.ErrUnavailable) && personID == userID {
				s.drop(id)
			}
			continue
		}
		if h.question != "" && live && id > out.QuestionSessionID {
			out.QuestionSessionID, out.Question = id, h.question
		}
		if h.screen != "" && h.screenAt.After(out.ScreenAt) {
			out.ScreenSessionID, out.Screen, out.ScreenAt = id, h.screen, h.screenAt
		}
	}
	return out
}

// session is the workspace and status of a machine's agent session.
func (s *Store) session(ctx context.Context, userID, machineID, sessionID int64) (int64, string, bool) {
	sess, err := s.p.Repo.GetSession(ctx, sessionID, userID)
	if err != nil || sess.MachineID != machineID || sess.WorkspaceID == 0 || sess.Kind == kindACPLogin {
		return 0, "", false
	}
	return sess.WorkspaceID, sess.Status, true
}

// may asks whether personID may still read it: the machine is theirs and on,
// and the terminal may be opened. live is that the session still waits. An
// ended one's row is removed, and its screen is read all the same: whose it was
// was checked as it arrived. An error that is not authz.ErrUnavailable is a no.
func (s *Store) may(ctx context.Context, sessionID int64, h held, personID int64) (live bool, err error) {
	m, err := s.p.Repo.GetMachine(ctx, h.machineID, h.userID)
	if err == nil && !m.Enabled {
		err = base.ErrNotFound
	}
	if err != nil {
		return false, unavailable(err)
	}
	if s.p.Allowed != nil {
		if err := s.p.Allowed(ctx, personID, h.userID, h.workspaceID, h.machineID); err != nil {
			return false, err
		}
	}
	sess, err := s.p.Repo.GetSession(ctx, sessionID, h.userID)
	if errors.Is(err, base.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, unavailable(err)
	}
	// Asking is what any server last recorded: one answered through another is
	// not this server's to show.
	return sess.MachineID == h.machineID && sess.Asking && !machine.SessionTerminal(sess.Status), nil
}

// unavailable marks a failed read as no answer: only a row that is not there
// is a no.
func unavailable(err error) error {
	if errors.Is(err, base.ErrNotFound) {
		return err
	}
	return errors.Join(authz.ErrUnavailable, err)
}

// put changes a session's text, and watches a new one.
func (s *Store) put(userID, workspaceID, machineID, sessionID int64, change func(*held)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	h, ok := s.held[sessionID]
	if !ok {
		ctx, cancel := context.WithCancel(context.Background())
		h = &held{userID: userID, workspaceID: workspaceID, machineID: machineID, stop: cancel}
		s.held[sessionID] = h
		recovery.Go("[terminal] keeping a text", func() { s.watch(ctx, sessionID, userID) })
	}
	change(h)
}

// watch forgets a session's text once its person may no longer read it, or its
// time is up.
func (s *Store) watch(ctx context.Context, sessionID, userID int64) {
	var out <-chan struct{}
	if s.p.KeptOut != nil {
		out = s.p.KeptOut(ctx, userID)
	}
	t := time.NewTicker(s.p.Every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-out:
			if ctx.Err() == nil {
				s.drop(sessionID)
			}
			return
		case <-t.C:
			s.recheck(ctx, sessionID)
		}
	}
}

func (s *Store) recheck(ctx context.Context, sessionID int64) {
	s.mu.Lock()
	s.expireLocked(sessionID)
	h, ok := s.held[sessionID]
	var was held
	if ok {
		was = *h
	}
	s.mu.Unlock()
	if !ok {
		return
	}
	switch live, err := s.may(ctx, sessionID, was, was.userID); {
	case errors.Is(err, authz.ErrUnavailable):
	case err != nil:
		s.drop(sessionID)
	case !live:
		s.Answered(was.machineID, sessionID)
	}
}

func (s *Store) drop(sessionID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropLocked(sessionID)
}

func (s *Store) dropLocked(sessionID int64) {
	if h, ok := s.held[sessionID]; ok {
		h.stop()
		delete(s.held, sessionID)
	}
}

// tidyLocked drops a session with nothing left to read.
func (s *Store) tidyLocked(sessionID int64) {
	if h, ok := s.held[sessionID]; ok && h.question == "" && h.screen == "" {
		s.dropLocked(sessionID)
	}
}

// expireLocked forgets a screen kept long enough.
func (s *Store) expireLocked(sessionID int64) {
	if h, ok := s.held[sessionID]; ok && h.screen != "" && s.now().Sub(h.screenAt) >= KeepScreen {
		h.screen = ""
		s.tidyLocked(sessionID)
	}
}

// capScreensLocked forgets an account's oldest screens over screensPerAccount.
func (s *Store) capScreensLocked(userID int64) {
	for {
		var oldest int64
		n := 0
		for id, h := range s.held {
			if h.userID != userID || h.screen == "" {
				continue
			}
			n++
			if oldest == 0 || h.screenAt.Before(s.held[oldest].screenAt) {
				oldest = id
			}
		}
		if n <= screensPerAccount {
			return
		}
		s.held[oldest].screen = ""
		s.tidyLocked(oldest)
	}
}

// clean keeps only what prints of text, at most maxLines lines and maxBytes
// bytes: the last of them, so of a question its choices.
func clean(text string, maxLines, maxBytes int) string {
	text = strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsPrint(r) && r != utf8.RuneError:
			return r
		}
		return -1
	}, text)
	lines := strings.Split(strings.Trim(text, "\n"), "\n")
	text = strings.Join(lines[max(0, len(lines)-maxLines):], "\n")
	if len(text) > maxBytes {
		text = strings.ToValidUTF8(text[len(text)-maxBytes:], "")
	}
	return strings.TrimRight(text, " \n")
}
