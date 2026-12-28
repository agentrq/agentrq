// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package sitetools

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/authz"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// ErrEnded is a share a browser announces again that another one has ended.
const ErrEnded err = "sitetools: the share was ended"

// ErrOldConnection is a write by a connection its browser has replaced.
const ErrOldConnection err = "sitetools: the browser has connected again"

const (
	errSocketClosed    err = "sitetools: socket closed"
	errStopped         err = "sharing was stopped or moved in another browser"
	errNoSuchWorkspace err = "no such workspace"
	errShareNotSaved   err = "could not save the share; try again"
	errNotAnOrigin     err = "not an origin: want https://host[:port] or http://localhost[:port]"
	errInsecureSite    err = "only https sites, and http://localhost, can be shared"
)

// Store is where shares live, narrowed for tests.
type Store interface {
	OwnsWorkspace(ctx context.Context, userID, workspaceID int64) (bool, error)
	// Home is the workspace a share into workspaceID is filed under: a fork's
	// parent, else itself.
	Home(ctx context.Context, workspaceID int64) (int64, error)
	// Connect numbers a browser's new connection. Once a later one has
	// connected, whatever this one writes is ErrOldConnection.
	Connect(ctx context.Context, userID int64, browserID string) (Browser, error)
	// Upsert reports the workspace the share is filed under, and changed when
	// it is new or moved to another one. With made, the browser had it already,
	// and it is not made anew: ErrEnded.
	Upsert(ctx context.Context, s Share, connectionID int64, made bool) (filed int64, changed bool, err error)
	// Delete reports the workspace the deleted share was in. A browser that
	// never had the share accepted leaves it.
	Delete(ctx context.Context, by Browser, origin string) (workspaceID int64, deleted bool, err error)
	// Forget is for a browser about to be told that its share is over: another
	// browser's is not its own, and its withdraw ends none.
	Forget(ctx context.Context, by Browser, origin string) error
	// Revoke removes s only while it is still that browser's and in that
	// workspace.
	Revoke(ctx context.Context, by Browser, s Share) (deleted bool, err error)
	ListForUser(ctx context.Context, userID int64) ([]Share, error)
}

// Share is one site shared into a workspace.
type Share = entity.SiteShare

// Browser is a browser on one of its connections.
type Browser = entity.SiteBrowser

// Handler serves the extension's browser socket.
type Handler struct {
	Hub   *Hub
	Store Store
	// Auth validates the ?ticket= and says who opened the connection, and
	// whose workspaces they work on: the shares are the account's, everything
	// about who may is the person's.
	Auth      func(r *http.Request) (personID, accountID int64, err error)
	OnShare   func(accountID, workspaceID int64, origin string)
	OnUnshare func(accountID, workspaceID int64, origin string)
	// Closed is whether an account is closed, whose browser is not connected.
	// Optional.
	Closed func(accountID int64) bool
	// Admit asks before a browser is let in whether its person still may be
	// here, as its ticket may be from before. Optional.
	Admit func(ctx context.Context, personID, accountID int64) error
	// KeptOut closes its channel once a person with a browser connected may no
	// longer be here, which closes the socket. Optional.
	KeptOut func(ctx context.Context, personID, accountID int64) <-chan struct{}
	// Shut is also, closed too once the account worked on is. Optional.
	Shut func(ctx context.Context, accountID int64, also <-chan struct{}) <-chan struct{}
	// MayShare asks whether the person may share a site into a workspace, r
	// being their socket's request; authz.ErrForbidden is no. It is asked at
	// each share and about what is shared while the socket is open, and a share
	// it refuses is removed. nil without an add-on that decides.
	MayShare func(ctx context.Context, r *http.Request, personID, workspaceID int64) error
	// PingPeriod defaults to 30 s.
	PingPeriod time.Duration
	// RecheckPeriod is how often MayShare is asked about what is shared; it
	// defaults to 30 s.
	RecheckPeriod time.Duration

	// announceWait is how long after a withdraw an announce may still be from
	// before it: shorter than a person takes to share the site again.
	announceWait time.Duration
	// listWait is how long a browser may take to read a list and withdraw.
	listWait time.Duration
	// stopWait is how long a stop that failed is tried again once the browser
	// has gone.
	stopWait time.Duration
}

const (
	writeWait = 10 * time.Second
	storeWait = 10 * time.Second
	// maxFrame fits the largest result plus its envelope.
	maxFrame = MaxResult + 64<<10
	// maxOrigin is what the column holds.
	maxOrigin = 255
)

const (
	defaultPingPeriod   = 30 * time.Second
	defaultAnnounceWait = 300 * time.Millisecond
	defaultListWait     = 2 * time.Second
)

var browserIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// upgrader allows every origin, as machine's does: the socket authenticates
// with a ticket in the URL, not a cookie, so there is no ambient credential
// for a foreign page to borrow.
var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(*http.Request) bool { return true },
}

// wsConn adapts a WebSocket to [Conn]. gorilla allows one writer at a time,
// and calls, refusals and pings all write.
type wsConn struct {
	ws *websocket.Conn

	mu     sync.Mutex
	closed bool
}

func (c *wsConn) Send(f Frame) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errSocketClosed
	}
	_ = c.ws.SetWriteDeadline(time.Now().Add(writeWait))
	return c.ws.WriteJSON(f)
}

func (c *wsConn) ping() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errSocketClosed
	}
	return c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeWait))
}

func (c *wsConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.ws.Close()
}

// ServeHTTP authenticates a browser and runs its connection.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	personID, accountID, err := h.Auth(r)
	if err != nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	// Asked before anything is stored or sent: its ticket may be from before.
	if h.Closed != nil && h.Closed(accountID) {
		http.Error(w, "the account is closed", http.StatusForbidden)
		return
	}
	if h.Admit != nil {
		switch err := h.Admit(r.Context(), personID, accountID); {
		case errors.Is(err, auth.ErrUnavailable):
			http.Error(w, "try again", http.StatusServiceUnavailable)
			return
		case err != nil:
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		}
	}
	browserID := r.URL.Query().Get("browser")
	if !browserIDPattern.MatchString(browserID) {
		http.Error(w, "browser must be 1-64 characters of A-Z, a-z, 0-9 and -", http.StatusBadRequest)
		return
	}

	// Outlives the request's context, which ends when ServeHTTP would.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Watched from before anything is stored, and asked again before the
	// browser is admitted: the store may take long.
	var shut <-chan struct{}
	if h.Shut != nil {
		shut = h.Shut(ctx, accountID, nil)
	}

	connecting, connected := context.WithTimeout(r.Context(), storeWait)
	by, err := h.Store.Connect(connecting, accountID, browserID)
	connected()
	if err != nil {
		log.Warn().Err(err).Int64("user_id", personID).Msg("[sitetools] connect")
		http.Error(w, "try again", http.StatusServiceUnavailable)
		return
	}
	select {
	case <-shut:
		http.Error(w, "the account is closed", http.StatusForbidden)
		return
	default:
	}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade has written its own response.
	}
	conn := &wsConn{ws: ws}
	if old := h.Hub.Add(personID, accountID, browserID, conn); old != nil {
		_ = old.Close()
	}
	s := newSocket(h, r, conn, personID, accountID, browserID)
	s.connectionID = by.ConnectionID
	defer func() {
		// First: what runs in the background may hold what finish waits for.
		cancel()
		h.Hub.Remove(accountID, browserID, conn)
		_ = conn.Close()
		s.finish()
	}()

	if err := s.greet(ctx); err != nil {
		// An empty list would make the extension forget its shares.
		log.Warn().Err(err).Int64("user_id", personID).Msg("[sitetools] shares")
		return
	}

	pingPeriod := h.PingPeriod
	if pingPeriod == 0 {
		pingPeriod = defaultPingPeriod
	}
	ws.SetReadLimit(maxFrame)
	pongWait := 2 * pingPeriod
	_ = ws.SetReadDeadline(time.Now().Add(pongWait))
	ws.SetPongHandler(func(string) error {
		return ws.SetReadDeadline(time.Now().Add(pongWait))
	})
	var keptOut <-chan struct{}
	if h.KeptOut != nil {
		keptOut = h.KeptOut(ctx, personID, accountID)
	}
	if h.Shut != nil {
		keptOut = h.Shut(ctx, accountID, keptOut)
	}
	go keepalive(ctx, keptOut, conn, pingPeriod)

	if h.MayShare != nil {
		go s.recheck(ctx)
	}
	for {
		var f Frame
		if err := ws.ReadJSON(&f); err != nil {
			return
		}
		s.handle(ctx, f)
		if h.MayShare != nil {
			// The pongs that came while the add-on was asked are not read yet.
			_ = ws.SetReadDeadline(time.Now().Add(pongWait))
		}
	}
}

func keepalive(ctx context.Context, keptOut <-chan struct{}, conn *wsConn, every time.Duration) {
	defer recovery.Log("[sitetools] keeping a socket", func() { _ = conn.Close() })
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-keptOut:
			_ = conn.Close() // ends the read loop
			return
		case <-t.C:
			if conn.ping() != nil {
				return
			}
		}
	}
}

// socket is one connection's state.
type socket struct {
	h         *Handler
	r         *http.Request
	conn      *wsConn
	personID  int64
	accountID int64
	browserID string
	// connectionID is as Store.Connect numbered it.
	connectionID                     int64
	announceWait, listWait, stopWait time.Duration
	// mu holds what the browser shares and withdraws apart from what revoke
	// removes, which it decides on a list that may be old by then.
	mu sync.Mutex
	// announced counts the announces of each origin, under mu.
	announced map[string]int
	// unanswered are the last announces of sites shared already that the add-on
	// did not answer about, by origin, under mu. recheck asks again.
	unanswered map[string]*Frame
	// listed is the workspace the browser was last told each origin is shared
	// into, under mu.
	listed map[string]string
	// accepted are the origins accepted on this socket and not withdrawn since,
	// under mu, and whether each was listed since: the browser then knows it as
	// made.
	accepted map[string]bool
	// ended are the last announces found out of date, by origin, under mu. The
	// browser drops or moves a share it knows as made once it reads the list,
	// and says so; one that does not is told at a ping.
	ended map[string]past
	// withdrawn are the origins withdrawn within announceWait, under mu: an
	// announce of the same share already on its way then is not a new one.
	withdrawn map[string]past
	// last is the workspace each origin was last announced for, under mu.
	last map[string]string
	// unclaimed are the shares the browser has not announced since it was told
	// of them on connecting, or stopped and could not be ended, under mu. The
	// Store leaves those it never had.
	unclaimed map[string]bool
	// stops are the origins of unclaimed that the person stopped on this
	// socket, under mu.
	stops map[string]bool
}

// past is what was over at a time: a share into workspaceID, or "" for one the
// browser has not announced on this socket.
type past struct {
	at          time.Time
	workspaceID string
}

func newSocket(h *Handler, r *http.Request, conn *wsConn, personID, accountID int64, browserID string) *socket {
	return &socket{h: h, r: r, conn: conn, personID: personID, accountID: accountID, browserID: browserID,
		accepted: map[string]bool{}, unclaimed: map[string]bool{}, stops: map[string]bool{},
		ended: map[string]past{}, withdrawn: map[string]past{}, last: map[string]string{},
		announceWait: cmp.Or(h.announceWait, defaultAnnounceWait), listWait: cmp.Or(h.listWait, defaultListWait), stopWait: cmp.Or(h.stopWait, storeWait)}
}

func (s *socket) browser() Browser {
	return Browser{UserID: s.accountID, BrowserID: s.browserID, ConnectionID: s.connectionID}
}

func (s *socket) handle(ctx context.Context, f Frame) {
	switch f.Type {
	case FrameAnnounce:
		if err := s.announce(ctx, f); err != nil {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.refuseAnnounce(ctx, &f, err)
		}
	case FrameWithdraw:
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.unanswered, f.Origin)
		delete(s.accepted, f.Origin)
		delete(s.ended, f.Origin)
		before := s.withdrawn[f.Origin]
		if time.Since(before.at) >= s.announceWait {
			before = past{}
		}
		if err := s.end(ctx, f.Origin); err != nil {
			s.stops[f.Origin] = true
			s.refuse(f.Origin, err)
		}
		// Timed once it is ended, which may take longer than the wait.
		maps.DeleteFunc(s.withdrawn, func(_ string, p past) bool { return time.Since(p.at) >= s.announceWait })
		if checkOrigin(f.Origin) == nil {
			// Withdrawn twice, it is still the same share.
			s.withdrawn[f.Origin] = past{time.Now(), cmp.Or(s.last[f.Origin], before.workspaceID)}
		}
		delete(s.last, f.Origin)
	case FramePing:
		// It has announced all it shares by now: the rest was stopped while it
		// had no connection, or when the store failed.
		s.settle(ctx)
	case FrameResult:
		s.h.Hub.Deliver(f)
	}
}

// settle ends the shares left unclaimed, and refuses the announces found out
// of date of a browser that still shows them as shared.
func (s *socket) settle(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for origin := range s.unclaimed {
		_ = s.end(ctx, origin) // asked again at the next ping
	}
	for origin, p := range s.ended {
		if time.Since(p.at) > s.listWait && s.forget(ctx, origin) {
			delete(s.ended, origin)
			s.refuse(origin, errStopped)
		}
	}
}

// finish tries the stops that failed again once the browser has gone: the
// extension closes the socket as the last site is stopped, and sends no ping.
// One that is back says itself what it shares, on its new connection.
func (s *socket) finish() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for until := time.Now().Add(s.stopWait); len(s.stops) > 0 && time.Now().Before(until); {
		s.mu.Unlock()
		time.Sleep(s.stopWait / 20)
		s.mu.Lock()
		for origin := range s.stops {
			_ = s.end(context.Background(), origin)
		}
	}
}

// forget leaves this browser no share of origin, so that the withdraw it
// answers a refusal with ends no other browser's; s.mu is held.
func (s *socket) forget(ctx context.Context, origin string) bool {
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	err := s.h.Store.Forget(ctx, s.browser(), origin)
	if err != nil && !s.old(err) {
		log.Warn().Err(err).Int64("user_id", s.personID).Msg("[sitetools] forget")
	}
	return err == nil // else at the next ping
}

// end removes the share of origin, if this browser has had it; s.mu is held.
func (s *socket) end(ctx context.Context, origin string) error {
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	ws, deleted, err := s.h.Store.Delete(ctx, s.browser(), origin)
	if err != nil && !s.old(err) {
		s.unclaimed[origin] = true
		return errTryAgain(err)
	}
	delete(s.unclaimed, origin)
	delete(s.stops, origin)
	if deleted {
		s.h.OnUnshare(s.accountID, ws, origin)
	}
	return nil
}

// old reports whether err is that the browser has connected again since, and
// then closes this connection: the later one says what the browser shares. A
// live one that is taken for old connects again.
func (s *socket) old(err error) bool {
	if !errors.Is(err, ErrOldConnection) {
		return false
	}
	_ = s.conn.Close()
	return true
}

func (s *socket) announce(ctx context.Context, f Frame) error {
	s.mu.Lock()
	if p := s.withdrawn[f.Origin]; time.Since(p.at) < s.announceWait && (p.workspaceID == "" || p.workspaceID == f.WorkspaceID) {
		defer s.mu.Unlock()
		s.outOfDate(ctx, &f)
		return nil
	}
	if s.ended[f.Origin].workspaceID != f.WorkspaceID {
		delete(s.ended, f.Origin) // it has read the list
	}
	if checkOrigin(f.Origin) == nil {
		s.last[f.Origin] = f.WorkspaceID
	}
	delete(s.unanswered, f.Origin)
	delete(s.unclaimed, f.Origin)
	delete(s.stops, f.Origin)
	s.mu.Unlock()
	return s.share(ctx, &f, false)
}

// share saves what f announces, once it may be. With again, f is one of
// unanswered, and is dropped when it no longer is by the time of the answer.
func (s *socket) share(ctx context.Context, f *Frame, again bool) error {
	if err := checkOrigin(f.Origin); err != nil {
		return err
	}
	workspaceID := monoflake.IDFromBase62(f.WorkspaceID).Int64()
	// Asked first, so one refused is answered as one that is not there, and an
	// add-on failing too.
	if err := s.mayShare(ctx, workspaceID); err != nil {
		if errors.Is(err, authz.ErrUnavailable) && s.made(ctx, workspaceID, f.Origin) {
			s.mu.Lock()
			defer s.mu.Unlock()
			if !again {
				if s.unanswered == nil {
					s.unanswered = map[string]*Frame{}
				}
				s.unanswered[f.Origin] = f
			}
			return nil
		}
		return err
	}
	ownsCtx, cancelOwns := context.WithTimeout(ctx, storeWait)
	defer cancelOwns()
	owns, err := s.h.Store.OwnsWorkspace(ownsCtx, s.accountID, workspaceID)
	if err != nil {
		return errTryAgain(err)
	}
	if !owns || workspaceID == 0 {
		return errNoSuchWorkspace
	}
	if err := ValidateTools(f.Tools); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if again && s.unanswered[f.Origin] != f {
		return nil
	}
	// Its own time: the question before may have taken long.
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	if s.announced == nil {
		s.announced = map[string]int{}
	}
	s.announced[f.Origin]++
	known, made := s.accepted[f.Origin]
	// One left unanswered was shared already.
	made = made || again
	filed, changed, err := s.h.Store.Upsert(ctx, Share{
		UserID:      s.accountID,
		WorkspaceID: workspaceID,
		Origin:      f.Origin,
		BrowserID:   s.browserID,
		InstanceID:  s.h.Hub.InstanceID(),
		LastURL:     f.LastURL,
		Tools:       f.Tools,
	}, s.connectionID, made)
	if s.old(err) {
		return nil
	}
	if errors.Is(err, ErrEnded) {
		delete(s.unanswered, f.Origin)
		s.outOfDate(ctx, f)
		return nil
	}
	if err != nil {
		return errTryAgain(err)
	}
	delete(s.unanswered, f.Origin)
	if changed {
		// Counted where it is filed, as its removal is.
		s.h.OnShare(s.accountID, filed, f.Origin)
	}
	delete(s.ended, f.Origin)
	s.accepted[f.Origin] = known
	// The browser drops a refused share it has not seen listed: list this one,
	// so that a later failure to announce it again leaves it. Once only: a
	// list moves the browser to the workspace it names, and it announces
	// that, so two announces for two workspaces would answer each other for
	// good.
	if known {
		return nil
	}
	if err := s.sendShares(ctx); err != nil {
		log.Warn().Err(err).Int64("user_id", s.personID).Msg("[sitetools] shares")
		return nil
	}
	// Moved by another browser in between, it is not known as made here yet.
	s.accepted[f.Origin] = s.listed[f.Origin] == f.WorkspaceID
	return nil
}

// outOfDate answers f, an announce of a share that is over with what is shared;
// s.mu is held.
func (s *socket) outOfDate(ctx context.Context, f *Frame) {
	s.ended[f.Origin] = past{time.Now(), f.WorkspaceID}
	if err := s.sendShares(ctx); err != nil {
		log.Warn().Err(err).Int64("user_id", s.personID).Msg("[sitetools] shares")
	}
}

// refuseAnnounce refuses the announce f; s.mu is held.
func (s *socket) refuseAnnounce(ctx context.Context, f *Frame, err error) {
	s.refuse(f.Origin, err)
	if errors.Is(err, errNoSuchWorkspace) {
		s.relist(ctx, f.Origin, f.WorkspaceID)
	}
}

// relist lists the shares again when a refused announce named what the
// browser was last told and that no longer holds: a fork merged or deleted
// since leaves its share to the parent, which the browser then announces.
// s.mu is held.
func (s *socket) relist(ctx context.Context, origin, workspaceID string) {
	if told, ok := s.listed[origin]; !ok || told != workspaceID {
		return
	}
	states, err := s.shareStates(ctx)
	if err == nil && !slices.ContainsFunc(states, func(st ShareState) bool { return st.Origin == origin && st.WorkspaceID == workspaceID }) {
		err = s.list(states)
	}
	if err != nil {
		log.Warn().Err(err).Int64("user_id", s.personID).Msg("[sitetools] shares")
	}
}

// made is whether the site is shared into workspaceID already. Such a share
// stays as it is while the add-on does not answer: the extension withdraws one
// it is told is refused before it knows it is made.
func (s *socket) made(ctx context.Context, workspaceID int64, origin string) bool {
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	home, err := s.h.Store.Home(ctx, workspaceID)
	if err != nil {
		return false
	}
	shares, err := s.h.Store.ListForUser(ctx, s.accountID)
	return err == nil && slices.ContainsFunc(shares, func(sh Share) bool { return sh.Origin == origin && sh.WorkspaceID == home })
}

// mayShare asks about a share into workspaceID, and about the workspace it
// would be filed under, a fork's parent.
func (s *socket) mayShare(ctx context.Context, workspaceID int64) error {
	if s.h.MayShare == nil {
		return nil
	}
	// One limit over both: the read loop, and the results it carries, waits.
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	// One that is not there has no home, and is asked about all the same.
	home, err := s.h.Store.Home(ctx, workspaceID)
	if errors.Is(err, entity.ErrNotFound) {
		home, err = workspaceID, nil
	}
	if err != nil {
		return errTryAgain(err)
	}
	for _, id := range slices.Compact([]int64{workspaceID, home}) {
		switch err := s.h.MayShare(ctx, s.r, s.personID, id); {
		case errors.Is(err, authz.ErrForbidden):
			return errNoSuchWorkspace
		case errors.Is(err, addon.ErrNotSignedIn):
			// One kept out is told nothing to try again: the socket ends.
			_ = s.conn.Close()
			return err
		case err != nil:
			log.Warn().Err(err).Msg("[sitetools] may share")
			return authz.ErrUnavailable
		}
	}
	return nil
}

// recheck removes what this browser shares and may no longer, until ctx ends:
// at once, for a share made before the no, and then every so often.
func (s *socket) recheck(ctx context.Context) {
	// Closed: a share MayShare now refuses would otherwise stay.
	defer recovery.Log("[sitetools] rechecking a socket", func() { _ = s.conn.Close() })
	t := time.NewTicker(cmp.Or(s.h.RecheckPeriod, defaultPingPeriod))
	defer t.Stop()
	for {
		s.revoke(ctx)
		s.askAgain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// askAgain asks about the announces left unanswered, which the browser does
// not send again: until then its site has the tools and the browser of before.
func (s *socket) askAgain(ctx context.Context) {
	s.mu.Lock()
	waiting := maps.Clone(s.unanswered)
	s.mu.Unlock()
	for origin, f := range waiting {
		err := s.share(ctx, f, true)
		if err == nil {
			continue
		}
		s.refuseUnanswered(ctx, origin, f, err)
	}
}

// refuseUnanswered refuses f, unless another announce of origin has come since.
func (s *socket) refuseUnanswered(ctx context.Context, origin string, f *Frame, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.unanswered[origin] == f {
		delete(s.unanswered, origin)
		s.refuseAnnounce(ctx, f, err)
	}
}

// revoke removes the shares MayShare now refuses. One it cannot answer about
// is left.
func (s *socket) revoke(ctx context.Context) {
	s.mu.Lock()
	before := maps.Clone(s.announced)
	s.mu.Unlock()
	shares, err := s.h.Store.ListForUser(ctx, s.accountID)
	if err != nil {
		log.Warn().Err(err).Int64("user_id", s.personID).Msg("[sitetools] shares")
		return
	}
	removed := false
	for _, share := range shares {
		if share.BrowserID != s.browserID || !s.forbidden(ctx, share) {
			continue
		}
		removed = s.remove(ctx, share, before[share.Origin]) || removed
	}
	// The browser forgets what is no longer listed.
	if removed {
		s.mu.Lock()
		defer s.mu.Unlock()
		if err := s.sendShares(ctx); err != nil {
			log.Warn().Err(err).Int64("user_id", s.personID).Msg("[sitetools] shares")
		}
	}
}

// forbidden reports whether MayShare now says no to where share is filed, or
// to the fork it was shared into.
func (s *socket) forbidden(ctx context.Context, share Share) bool {
	refused := func(id int64) bool { return errors.Is(s.h.MayShare(ctx, s.r, s.personID, id), authz.ErrForbidden) }
	if refused(share.WorkspaceID) {
		return true
	}
	if share.ForkWorkspaceID == 0 || !refused(share.ForkWorkspaceID) {
		return false
	}
	// A fork merged or deleted since it was listed is refused as one that is
	// not there, and has left its share to the parent.
	home, err := s.h.Store.Home(ctx, share.ForkWorkspaceID)
	return err == nil && home == share.WorkspaceID
}

// remove removes a refused share, unless it was withdrawn or announced again
// since it was listed, when it had been announced that often: the next recheck
// asks about it as it is then.
func (s *socket) remove(ctx context.Context, refused Share, announced int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.announced[refused.Origin] != announced {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	deleted, err := s.h.Store.Revoke(ctx, s.browser(), refused)
	if s.old(err) {
		return false
	}
	if err != nil {
		log.Warn().Err(err).Int64("user_id", s.personID).Msg("[sitetools] remove a refused share")
		return false
	}
	if deleted {
		s.h.OnUnshare(s.accountID, refused.WorkspaceID, refused.Origin)
		s.refuse(refused.Origin, errNoSuchWorkspace)
	}
	return deleted
}

// greet tells a browser that connects what is shared, and notes what it is to
// announce.
func (s *socket) greet(ctx context.Context) error {
	shares, err := s.shares(ctx)
	if err != nil {
		return err
	}
	for _, share := range shares {
		s.unclaimed[share.Origin] = true
	}
	return s.list(statesOf(shares))
}

func (s *socket) shares(ctx context.Context) ([]Share, error) {
	ctx, cancel := context.WithTimeout(ctx, storeWait)
	defer cancel()
	return s.h.Store.ListForUser(ctx, s.accountID)
}

// sendShares lists the account's shares to the browser. s.mu is held, or
// nothing else runs on s yet; so for shareStates and list.
func (s *socket) sendShares(ctx context.Context) error {
	states, err := s.shareStates(ctx)
	if err != nil {
		return err
	}
	return s.list(states)
}

// shareStates is the account's shares as the browser is told of them.
func (s *socket) shareStates(ctx context.Context) ([]ShareState, error) {
	shares, err := s.shares(ctx)
	if err != nil {
		return nil, err
	}
	return statesOf(shares), nil
}

func statesOf(shares []Share) []ShareState {
	states := make([]ShareState, 0, len(shares))
	for _, share := range shares {
		allow := share.AlwaysAllow
		if allow == nil {
			allow = []string{}
		}
		// A fork's share is named as the fork's, as the browser announced it.
		workspaceID := monoflake.ID(cmp.Or(share.ForkWorkspaceID, share.WorkspaceID)).String()
		states = append(states, ShareState{Origin: share.Origin, WorkspaceID: workspaceID, AlwaysAllow: allow})
	}
	return states
}

func (s *socket) list(states []ShareState) error {
	s.listed = make(map[string]string, len(states))
	for _, st := range states {
		s.listed[st.Origin] = st.WorkspaceID
	}
	return s.conn.Send(Frame{Type: FrameShares, Shares: states})
}

func (s *socket) refuse(origin string, err error) {
	// All but what is wrong with the site itself, its origin or its tools.
	retry := errors.Is(err, authz.ErrUnavailable) ||
		errors.Is(err, errShareNotSaved) || errors.Is(err, errNoSuchWorkspace) || errors.Is(err, errStopped)
	_ = s.conn.Send(Frame{Type: FrameRefused, Origin: origin, Error: err.Error(), Retry: retry})
}

// errTryAgain logs a storage failure and tells the browser only to retry.
func errTryAgain(err error) error {
	log.Warn().Err(err).Msg("[sitetools] store")
	return errShareNotSaved
}

// checkOrigin accepts an origin as `new URL(url).origin` spells it:
// https://host[:port], or http://localhost[:port], and nothing after.
func checkOrigin(origin string) error {
	u, err := url.Parse(origin)
	if err != nil || len(origin) > maxOrigin || u.Hostname() == "" || origin != u.Scheme+"://"+u.Host || u.Host != strings.ToLower(u.Host) {
		return errNotAnOrigin
	}
	if u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost") {
		return errInsecureSite
	}
	return nil
}
