// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"crypto/rand"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/controller/acpv1"
	"github.com/agentrq/agentrq/backend/internal/controller/machine"
	"github.com/agentrq/agentrq/backend/internal/controller/maintenance"
	"github.com/agentrq/agentrq/backend/internal/controller/sitetools"
	"github.com/agentrq/agentrq/backend/internal/repository/dbconn"
	maintenancerepo "github.com/agentrq/agentrq/backend/internal/repository/maintenance"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/agentrq/agentrq/backend/internal/service/memq"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

// eventMaintenance tells every open page to look whether maintenance began
// or ended.
const eventMaintenance = "server.maintenance"

// maintenanceTimes are the controller's; a test makes them shorter.
var maintenanceTimes maintenance.Params

// schemaRelease names this release with the tables it migrates.
func schemaRelease(version string) string {
	return maintenancerepo.Release(version, migratedModels())
}

// newMaintenance is maintenance mode on db, as it stands, asked by every
// write from here on.
func newMaintenance(ctx context.Context, db dbconn.DBConn, c config.Service, links *lateLinks) (maintenance.Controller, error) {
	p := maintenanceTimes
	p.Repository, p.ID, p.Release = maintenancerepo.New(db), rand.Text(), schemaRelease(c.Version())
	p.Name, _ = os.Hostname()
	p.Closing, p.Ended, p.Idle, p.Flush = links.close, links.tell, links.idle, links.flush
	m := maintenance.New(p)
	if err := m.Load(ctx); err != nil {
		return nil, err
	}
	if err := dbconn.SetGate(db.Conn(ctx), m); err != nil {
		return nil, err
	}
	if m.Now().Active() {
		zlog.Warn().Msg("maintenance: the database is in maintenance mode, only admins are served until one switches it off")
	}
	return m, nil
}

// afterMaintenance runs a step of the start that writes: at once, or, on a
// server that starts in maintenance, when that is over.
func afterMaintenance(ctx context.Context, m maintenance.Controller, step func() error) func() error {
	if step == nil {
		return nil
	}
	return func() error {
		if !m.Now().Active() {
			return step()
		}
		recovery.Go("maintenance: a step left from the start", func() {
			end, ok := m.Begin(ctx)
			if !ok {
				return
			}
			defer end()
			if err := step(); err != nil {
				zlog.Error().Err(err).Msg("maintenance: a step left from the start failed")
			}
		})
		return nil
	}
}

// startAddOnsLater starts them once maintenance is over: a start may write,
// and the server's own would wait for it. The add-ons answered are stopped
// only where they were started. over is closed once it is done with them.
func startAddOnsLater(ctx context.Context, m maintenance.Controller, built []builtAddOn, over chan struct{}) []builtAddOn {
	started := make([]bool, len(built))
	recovery.Go("maintenance: starting the add-ons", func() {
		defer close(over)
		for i, b := range built {
			// Not held through the start, whose own work asks for rounds.
			end, ok := m.Begin(ctx)
			if !ok {
				return
			}
			end()
			if b.parts.Start != nil {
				if err := b.parts.Start(ctx); err != nil {
					zlog.Error().Err(err).Str("add_on", b.name).Msg("maintenance: an add-on did not start after it")
					continue
				}
			}
			started[i] = true
		}
	})
	out := slices.Clone(built)
	for i, b := range built {
		if b.parts.Stop == nil {
			continue
		}
		out[i].parts.Stop = func(ctx context.Context) error {
			select {
			case <-over:
			case <-ctx.Done():
				return ctx.Err()
			}
			if !started[i] {
				return nil
			}
			return b.parts.Stop(ctx)
		}
	}
	return out
}

type (
	// maintenanceLinks is what this server closes, waits for and writes as
	// maintenance begins.
	maintenanceLinks struct {
		machines  *machine.Registry
		terminals *machine.Relay
		browsers  *sitetools.Hub
		acp       *acpv1.Hub
		bus       *eventbus.Bus
		mail      memq.Service
		slack     *sync.WaitGroup
		flush     []interface{ Flush() }
	}

	// lateLinks are those once the server is built: the controller is there
	// before them.
	lateLinks struct {
		at atomic.Pointer[maintenanceLinks]
	}
)

func (l *lateLinks) set(links maintenanceLinks) { l.at.Store(&links) }

func (l *lateLinks) tell() {
	if at := l.at.Load(); at != nil {
		at.bus.Broadcast(eventbus.Event{Type: eventMaintenance, Payload: struct{}{}})
	}
}

// close ends the sockets that would go on bringing work, for their clients to
// ask again and be told, and tells the open pages. The streams of pages and
// agents stay: nothing comes in by them.
func (l *lateLinks) close() {
	l.tell()
	at := l.at.Load()
	if at == nil {
		return
	}
	for _, id := range at.machines.Machines() {
		at.machines.Drop(id)
	}
	at.terminals.CloseEvery()
	at.browsers.CloseEvery()
	at.acp.CloseEvery("the server is in maintenance")
}

// idle is whether no email and no Slack request is still worked on. No
// request is under way when it is asked, so none begins.
func (l *lateLinks) idle() bool {
	at := l.at.Load()
	if at == nil {
		return true
	}
	if !at.mail.Idle() {
		return false
	}
	select {
	case <-ending(at.slack.Wait):
		return true
	case <-time.After(slackLook):
		return false
	}
}

const slackLook = 10 * time.Millisecond

func (l *lateLinks) flush() {
	if at := l.at.Load(); at != nil {
		for _, f := range at.flush {
			f.Flush()
		}
	}
}
