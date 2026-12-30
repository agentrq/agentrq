// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package terminalaccess is the terminal socket's authorisation boundary:
// whether a request may watch a session, and as whom.
package terminalaccess

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/rootaccount"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// Lookup answers "may this request watch this session, and as whom".
//
// It is the authorisation boundary for the terminal socket, and it is
// deliberately not the relay's job: the relay copies bytes, and a component
// that copies bytes should not also be the thing deciding who may see them.
type Lookup struct {
	Repo   base.Repository
	Tokens auth.TokenService
	// Authn says who a session stands for.
	Authn auth.Authenticator
	// Allowed asks whether who may attach to a session in workspaceID on
	// machineID, and answers the watch an open terminal keeps; nil without an
	// add-on that decides.
	Allowed func(r *http.Request, who auth.Identity, workspaceID, machineID int64) (machine.Watch, error)
	// Closed is whether an account is closed, which opens no terminal, not by
	// a ticket made while it was open either. nil closes nobody.
	Closed func(userID int64) bool
}

// viewer is the base62 ids of who is asking and of the account they work on,
// by whichever of the two credentials the socket accepts.
//
// A ticket is preferred because it is the one that always works. The cookie
// only reaches this endpoint from a page on the server's own origin: the
// desktop app's page is served from app://, Electron's handler forwards HTTP
// but not WebSocket upgrades, so the socket URL there is necessarily absolute
// and its upgrade is cross-site — and a browser withholds a SameSite=Lax
// cookie from a cross-site request. That is why the desktop terminal sat on
// "connecting" and the browser's worked.
//
// The cookie stays accepted rather than being replaced. It is the same
// authorisation either way, it costs nothing to keep, and dropping it would
// mean a page loaded before a deploy loses its terminal on the next reconnect
// for no reason anybody could see.
func (l Lookup) viewer(r *http.Request, sessionID uint64) (personID, accountID string, err error) {
	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		// Bound to this session, not merely to this person. A ticket is a
		// bearer credential in a URL, so the narrowest scope that still works
		// is the right one.
		claims, err := l.Tokens.ValidateTerminalTicket(ticket, strconv.FormatUint(sessionID, 10))
		if err != nil {
			return "", "", err
		}
		return claims.Subject, claims.AccountID(), nil
	}

	token := auth.SessionCookie(l.Tokens, auth.CookieValues(r, "at"))
	if token == "" {
		return "", "", http.ErrNoCookie
	}
	who, err := l.Authn.Authenticate(r.Context(), token)
	// A ticket names the account it was made for; a cookie's page says it here.
	if err == nil && !who.ShowsAccount(auth.PageAccount(r)) {
		err = auth.ErrPageAccount
	}
	return who.PersonID, who.AccountID(), err
}

func (l Lookup) LookupSession(r *http.Request, sessionID uint64) (machine.Attachment, error) {
	person, account, err := l.viewer(r, sessionID)
	if err != nil {
		return machine.Attachment{}, err
	}
	personID := monoflake.IDFromBase62(person).Int64()
	accountID := monoflake.IDFromBase62(account).Int64()
	if personID == 0 || accountID == 0 {
		return machine.Attachment{}, fmt.Errorf("app: unreadable subject")
	}
	if l.Closed != nil && l.Closed(accountID) {
		return machine.Attachment{}, fmt.Errorf("app: the account is closed")
	}

	// A ticket lives a minute: whether its person may still work on the account
	// is asked before anything is attached. A cookie's session has been asked,
	// and root is never kept from its own.
	if !(personID == rootaccount.ID && accountID == personID) && r.URL.Query().Get("ticket") != "" {
		u, err := l.Repo.SystemGetUser(r.Context(), personID)
		if err != nil {
			return machine.Attachment{}, err
		}
		who := mapper.FromUserModelToIdentity(personID, u)
		if accountID != personID {
			who.Account = account
		}
		if err := l.Authn.Recheck(r.Context(), who); err != nil {
			return machine.Attachment{}, err
		}
	}

	// Scoped to the account by the query itself rather than by a check after it.
	// A session belonging to somebody else is not found, which is also the
	// right thing to tell the caller.
	var m model.Machine
	sess, err := l.Repo.GetSession(r.Context(), int64(sessionID), accountID)
	if err == nil {
		m, err = l.Repo.GetMachine(r.Context(), sess.MachineID, accountID)
	}
	if err != nil {
		if l.Allowed == nil {
			return machine.Attachment{}, err
		}
		// Asked about all the same, as id 0: an add-on that fails must not
		// tell this one from one that is there.
		sess, m = model.Session{}, model.Machine{}
	}

	u, userErr := l.Repo.SystemGetUser(r.Context(), personID)
	var watch machine.Watch
	if l.Allowed != nil {
		// A ticket names the person by id alone, so who they are is read.
		if userErr != nil {
			return machine.Attachment{}, userErr
		}
		who := mapper.FromUserModelToIdentity(personID, u)
		if account != person {
			who.Account = account
		}
		var refusal error
		if watch, refusal = l.Allowed(r, who, sess.WorkspaceID, m.ID); refusal != nil {
			return machine.Attachment{}, refusal
		}
		if err != nil {
			return machine.Attachment{}, err
		}
	}

	// A display name, never the email address: presence answers "who else is
	// typing", which does not require handing every viewer another person's
	// contact details. A user with no name set is still someone, so they get
	// a placeholder rather than an empty entry nobody can interpret.
	name := "Someone"
	if userErr == nil && u.Name != "" {
		name = u.Name
	}

	return machine.Attachment{
		MachineID:   m.ID,
		InstanceID:  m.InstanceID,
		PersonID:    personID,
		AccountID:   accountID,
		WorkspaceID: sess.WorkspaceID,
		ViewerName:  name,
		Watch:       watch,
	}, nil
}
