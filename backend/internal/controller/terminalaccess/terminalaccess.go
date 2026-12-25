// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package terminalaccess is the terminal socket's authorisation boundary:
// whether a request may watch a session, and as whom.
package terminalaccess

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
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
}

// viewer is the base62 id of who is asking, by whichever of the two credentials the
// socket accepts.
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
func (l Lookup) viewer(r *http.Request, sessionID uint64) (string, error) {
	if ticket := r.URL.Query().Get("ticket"); ticket != "" {
		// Bound to this session, not merely to this person. A ticket is a
		// bearer credential in a URL, so the narrowest scope that still works
		// is the right one.
		claims, err := l.Tokens.ValidateTerminalTicket(ticket, strconv.FormatUint(sessionID, 10))
		if err != nil {
			return "", err
		}
		return claims.Subject, nil
	}

	cookie, err := r.Cookie("at")
	if err != nil {
		return "", err
	}
	who, err := l.Authn.Authenticate(r.Context(), cookie.Value)
	return who.UserID, err
}

func (l Lookup) LookupSession(r *http.Request, sessionID uint64) (machine.Attachment, error) {
	viewer, err := l.viewer(r, sessionID)
	if err != nil {
		return machine.Attachment{}, err
	}
	userID := monoflake.IDFromBase62(viewer).Int64()
	if userID == 0 {
		return machine.Attachment{}, fmt.Errorf("app: unreadable subject")
	}

	// Scoped to the user by the query itself rather than by a check after it.
	// A session belonging to somebody else is not found, which is also the
	// right thing to tell the caller.
	sess, err := l.Repo.GetSession(r.Context(), int64(sessionID), userID)
	if err != nil {
		return machine.Attachment{}, err
	}
	m, err := l.Repo.GetMachine(r.Context(), sess.MachineID, userID)
	if err != nil {
		return machine.Attachment{}, err
	}

	// A display name, never the email address: presence answers "who else is
	// typing", which does not require handing every viewer another person's
	// contact details. A user with no name set is still someone, so they get
	// a placeholder rather than an empty entry nobody can interpret.
	name := "Someone"
	var keptOut func(context.Context) bool
	if u, err := l.Repo.SystemGetUser(r.Context(), userID); err == nil {
		if u.Name != "" {
			name = u.Name
		}
		// By the account, not the request: a ticket says no more than an id,
		// and root is known by its address.
		who := auth.Identity{UserID: viewer, Email: u.Email, Name: u.Name, Picture: u.Picture}
		keptOut = func(ctx context.Context) bool {
			return errors.Is(l.Authn.Recheck(ctx, who), addon.ErrNotSignedIn)
		}
	}

	return machine.Attachment{
		MachineID:   m.ID,
		InstanceID:  m.InstanceID,
		UserID:      userID,
		WorkspaceID: sess.WorkspaceID,
		ViewerName:  name,
		KeptOut:     keptOut,
	}, nil
}
