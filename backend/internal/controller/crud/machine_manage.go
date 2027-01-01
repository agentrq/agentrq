// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/audit"
	"github.com/mustafaturan/monoflake"

	machinerules "github.com/agentrq/agentrq/backend/internal/controller/machine"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/daemon/wire"
)

// MachineManageController is the control panel's view of enrolled machines.
type MachineManageController interface {
	ListMachines(ctx context.Context, req entity.ListMachinesRequest) (*entity.ListMachinesResponse, error)
	GetMachine(ctx context.Context, req entity.GetMachineRequest) (*entity.GetMachineResponse, error)
	UpdateMachine(ctx context.Context, req entity.UpdateMachineRequest) (*entity.UpdateMachineResponse, error)
	DeleteMachine(ctx context.Context, req entity.DeleteMachineRequest) error
	// CountRunningAgents counts the agents an account has starting or
	// running, on all its machines.
	CountRunningAgents(ctx context.Context, userID string) (int, error)
	// RecordMachineMetrics stores what a daemon reported about its machine.
	// Not part of the control panel's surface — the daemon socket calls it —
	// but it belongs here rather than in a handler reaching for the
	// repository.
	RecordMachineMetrics(ctx context.Context, req entity.RecordMachineMetricsRequest) error
	RecordAvailableVersion(ctx context.Context, req entity.RecordAvailableVersionRequest) error
	RecordMachineVersion(ctx context.Context, req entity.RecordMachineVersionRequest) error
	ApproveMachineUpdate(ctx context.Context, req entity.ApproveMachineUpdateRequest) (*entity.ApproveMachineUpdateResponse, error)
	RestartDaemon(ctx context.Context, req entity.RestartDaemonRequest) (*entity.RestartDaemonResponse, error)
	RecordMachineCommand(ctx context.Context, req entity.RecordMachineCommandRequest)
	// MachineCredential is whether a connected machine is held, and the new
	// token to send it; the daemon socket calls it.
	MachineCredential(ctx context.Context, req entity.MachineCredentialRequest) (*entity.MachineCredentialResponse, error)
	MachineTokenNotKept(ctx context.Context, req entity.MachineTokenNotKeptRequest) (bool, error)
	ConfirmMachine(ctx context.Context, req entity.ConfirmMachineRequest) error
	// MachineSessionLimit is the limit to send a machine's daemon, and the
	// one that applies there; the daemon socket calls it.
	MachineSessionLimit(ctx context.Context, req entity.MachineSessionLimitRequest) (*entity.MachineSessionLimitResponse, error)
}

// MachineMaxSessions is machines.maxSessions: the most agents one account may
// run on a machine. A machine's owner can set a lower cap, never a higher one.
// 0 is no ceiling.
var MachineMaxSessions = DefaultMachineMaxSessions

// DefaultMachineMaxSessions is machines.maxSessions when it is not set.
const DefaultMachineMaxSessions = 20

// MaxMachineSessionsOverride bounds a machine's own cap when the server sets
// no ceiling; 0 (no cap) is the way past it.
const MaxMachineSessionsOverride = 1000

// sessionLimit is the cap that applies to m: its own, held to the server's
// ceiling, so lowering the ceiling also lowers every cap set above it.
func sessionLimit(m model.Machine) int {
	ceiling := MachineMaxSessions
	if m.MaxSessions == nil {
		return ceiling
	}
	if own := *m.MaxSessions; ceiling == 0 || (own > 0 && own < ceiling) {
		return own
	}
	return ceiling
}

// appliedLimit is the cap that holds m: the server's, or an older daemon's own
// when that is lower, with the setting it comes from. One too old to report
// its caps is named, since its own may be lower.
func appliedLimit(m model.Machine) (int, string) {
	limit := sessionLimit(m)
	if d := m.DaemonLimit; d != nil && *d > 0 && (limit == 0 || *d < limit) {
		return *d, entity.SessionLimitSource(m.DaemonLimitFrom).String()
	}
	if entity.SessionLimitSource(m.DaemonLimitFrom) == entity.SessionLimitFromOlderDaemon {
		return limit, entity.SessionLimitFromOlderDaemon.String()
	}
	return limit, ""
}

// daemonLimit is the cap among a daemon's own that holds it lowest, and which
// one it is. Only an older daemon has any. One from the server is the server's
// limit, read fresh from the row, and the automatic machine cap is never below
// the per-profile caps it is worked out from. A daemon that reports no caps is
// older still.
func daemonLimit(c *entity.DaemonCaps) (*int, entity.SessionLimitSource) {
	if c == nil {
		return nil, entity.SessionLimitFromOlderDaemon
	}
	var limit *int
	from := entity.SessionLimitFromServer
	consider := func(n int, src entity.SessionLimitSource) {
		if n > 0 && (limit == nil || n < *limit) {
			limit, from = &n, src
		}
	}
	switch c.PerProfileFrom {
	case entity.DaemonCapFlag:
		consider(c.PerProfile, entity.SessionLimitFromProfileFlag)
	case entity.DaemonCapEnv:
		consider(c.PerProfile, entity.SessionLimitFromProfileEnv)
	case entity.DaemonCapDefault:
		consider(c.PerProfile, entity.SessionLimitFromProfileDefault)
	}
	switch c.PerMachineFrom {
	case entity.DaemonCapFlag:
		consider(c.PerMachine, entity.SessionLimitFromMachineFlag)
	case entity.DaemonCapEnv:
		consider(c.PerMachine, entity.SessionLimitFromMachineEnv)
	}
	return limit, from
}

// checkMaxSessions refuses a cap the server's ceiling does not allow.
func checkMaxSessions(n int) error {
	if ceiling := MachineMaxSessions; ceiling > 0 && (n < 1 || n > ceiling) {
		return entity.NewLaunchError(entity.ErrLaunchInvalid,
			fmt.Sprintf("maxSessions must be between 1 and %d, the server's limit, or null for the server's", ceiling))
	}
	if n < 0 || n > MaxMachineSessionsOverride {
		return entity.NewLaunchError(entity.ErrLaunchInvalid,
			fmt.Sprintf("maxSessions must be between 0 and %d, or null for the server's", MaxMachineSessionsOverride))
	}
	return nil
}

// sameLimit reports whether two machine caps are the same, nil included.
func sameLimit(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// machineView is toMachineView with what only this server's connection says,
// asked only of a machine whose row names this server: an agentrqd that cannot
// keep a new token is asked about at its next connect, however it is renewed.
// One that has not said what it can do may be such a one, and only one that
// has said so is told to update.
func (c *controller) machineView(m model.Machine, now time.Time, sessions int, number int64) entity.MachineView {
	v := toMachineView(m, now, sessions, number)
	if c.machines != nil && m.InstanceID == c.machines.InstanceID() {
		if connected, said, can := c.machines.Says(m.ID, wire.CapabilityRenewToken); connected && !can {
			v.WillNeedConfirmation, v.NeedsUpdate = true, said
		}
	}
	return v
}

// toMachineView renders a machine for the API, deriving online from the last
// heartbeat rather than reading a stored flag.
func toMachineView(m model.Machine, now time.Time, sessions int, number int64) entity.MachineView {
	var lastSeen time.Time
	if m.LastSeenAt != nil {
		lastSeen = *m.LastSeenAt
	}
	applied, from := appliedLimit(m)
	view := entity.MachineView{
		ID:               monoflake.ID(m.ID).String(),
		Name:             m.Name,
		Hostname:         m.Hostname,
		OS:               m.OS,
		Arch:             m.Arch,
		Version:          m.Version,
		Enabled:          m.Enabled,
		Online:           machinerules.IsOnline(lastSeen, now, machinerules.OnlineThreshold),
		LastSeenAt:       m.LastSeenAt,
		CreatedAt:        m.CreatedAt,
		AvailableVersion: m.AvailableVersion,
		Sessions:         sessions,
		MaxSessions:      m.MaxSessions,
		SessionLimit:     applied,
		SessionLimitFrom: from,
		SessionCeiling:   MachineMaxSessions,
		Metrics:          toMetricsView(m),
	}
	view.NeedsConfirmation = machinerules.Held(standing(m), number, m.ConnectedFrom)
	view.TokenNotKept = view.NeedsConfirmation && m.TokenNotKeptAt != nil
	// Where from, for whoever is asked whether a machine is theirs.
	if view.Online || view.NeedsConfirmation {
		view.ConnectedFrom, view.ConnectedSince = m.ConnectedFrom, m.ConnectedAt
	}
	view.CredentialStale = !view.NeedsConfirmation && m.TokenNumber < number
	view.WillNeedConfirmation = view.NeedsConfirmation || !view.Online || m.InstanceID == "" || machinerules.Contested(m.ContestedAt, now)
	return view
}

// toMetricsView renders the last snapshot, or nothing.
//
// Nothing when the machine has never reported: a zeroed struct would say this
// box has no memory and an idle CPU, which is a confident lie where "we have
// not heard" is the truth.
func toMetricsView(m model.Machine) *entity.MachineMetricsView {
	if m.MetricsAt == nil {
		return nil
	}
	v := &entity.MachineMetricsView{
		MemTotal:     m.MemTotal,
		MemAvailable: m.MemAvailable,
		CPUPercent:   m.CPUPercent,
		UptimeSec:    m.UptimeSec,
		ReportedAt:   *m.MetricsAt,
	}
	// Both of these are stored as JSON because they are lists whose length is
	// a property of the machine. A column each would mean deciding how many
	// filesystems a machine is allowed to have.
	if m.LoadAvg != "" {
		var avg []float64
		if err := json.Unmarshal([]byte(m.LoadAvg), &avg); err == nil {
			v.LoadAvg = avg
		}
	}
	if len(m.Disks) > 0 {
		var disks []entity.MachineDiskView
		if err := json.Unmarshal(m.Disks, &disks); err == nil {
			v.Disks = disks
		}
	}
	return v
}

// maxVersionLen is a version's varchar(64) column. A longer version is
// refused, never cut: a cut one names some other release, and an update
// approved to it cannot be taken back.
const maxVersionLen = 64

var errVersionTooLong = fmt.Errorf("a version is at most %d characters of valid UTF-8", maxVersionLen)

func fitsVersion(v string) bool {
	return utf8.ValidString(v) && utf8.RuneCountInString(v) <= maxVersionLen
}

// RecordAvailableVersion stores a release a daemon has found, or clears it.
func (c *controller) RecordAvailableVersion(ctx context.Context, req entity.RecordAvailableVersionRequest) error {
	if req.MachineID == 0 {
		return fmt.Errorf("invalid machine id")
	}
	if !fitsVersion(req.Version) {
		return errVersionTooLong
	}
	return c.repository.RecordAvailableVersion(ctx, req.MachineID, req.Version)
}

// ApproveMachineUpdate reads the machine an approval is for.
//
// It does not send anything — the socket lives in the handler — but it is what
// decides whether the caller may ask, and it refuses an approval for a version
// the machine has not actually offered. Somebody agreeing to lose their
// sessions agreed to lose them for a particular release.
func (c *controller) ApproveMachineUpdate(ctx context.Context, req entity.ApproveMachineUpdateRequest) (*entity.ApproveMachineUpdateResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || id == 0 {
		return nil, entity.ErrNotFound
	}
	m, err := c.repository.GetMachine(ctx, id, uid)
	if err != nil {
		return nil, err
	}
	if m.AvailableVersion == "" {
		return nil, ErrNoUpdateOffered
	}
	if req.Version != "" && req.Version != m.AvailableVersion {
		return nil, ErrNoUpdateOffered
	}
	return &entity.ApproveMachineUpdateResponse{MachineID: m.ID, Version: m.AvailableVersion, RunningVersion: m.Version}, nil
}

// RestartDaemon reads the machine a restart is for, scoped to its owner. Like
// ApproveMachineUpdate it sends nothing: the socket lives in the handler.
func (c *controller) RestartDaemon(ctx context.Context, req entity.RestartDaemonRequest) (*entity.RestartDaemonResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || id == 0 {
		return nil, entity.ErrNotFound
	}
	m, err := c.repository.GetMachine(ctx, id, uid)
	if err != nil {
		return nil, err
	}
	return &entity.RestartDaemonResponse{MachineID: m.ID, RunningVersion: m.Version}, nil
}

// RecordMachineCommand counts a restart, an update or a custom agent change
// a person sent a machine.
//
// Emitted by the handler once the daemon has been sent it, like
// RecordSessionKill, and with no error for the same reason: the command has
// gone, and failing the request over a counter would report a failure that
// did not happen. Workspace 0, as for every machine action.
func (c *controller) RecordMachineCommand(ctx context.Context, req entity.RecordMachineCommandRequest) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return
	}
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       req.Action,
		UserID:       uid,
		ResourceType: entity.ResourceMachine,
		ResourceID:   req.MachineID,
		Actor:        entity.ActorHuman,
	})
}

// ErrNoUpdateOffered covers both "there is nothing to install" and "that is
// not what this machine offered".
//
// One error, because the caller does the same thing in either case: reload the
// machine and look again. Telling them apart would only matter to somebody
// guessing version numbers.
const ErrNoUpdateOffered err = "that machine has not offered that update"

// RecordMachineVersion stores what a daemon says it is running.
func (c *controller) RecordMachineVersion(ctx context.Context, req entity.RecordMachineVersionRequest) error {
	if req.MachineID == 0 {
		return fmt.Errorf("invalid machine id")
	}
	if !fitsVersion(req.Version) {
		return errVersionTooLong
	}
	return c.repository.RecordMachineVersion(ctx, req.MachineID, req.Version)
}

// RecordMachineMetrics stores the latest snapshot and nothing historical.
func (c *controller) RecordMachineMetrics(ctx context.Context, req entity.RecordMachineMetricsRequest) error {
	if req.MachineID == 0 {
		return fmt.Errorf("invalid machine id")
	}
	at := req.ReportedAt
	if at.IsZero() {
		at = time.Now()
	}
	m := model.Machine{
		ID:           req.MachineID,
		MemTotal:     req.MemTotal,
		MemAvailable: req.MemAvailable,
		CPUPercent:   req.CPUPercent,
		UptimeSec:    req.UptimeSec,
		MetricsAt:    &at,
	}
	limit, from := daemonLimit(req.Caps)
	m.DaemonLimit, m.DaemonLimitFrom = limit, uint8(from)
	// Absent rather than empty when the platform has none, so the view can
	// tell "no load average here" from "a load average of zero".
	if len(req.LoadAvg) > 0 {
		if b, err := json.Marshal(req.LoadAvg); err == nil {
			m.LoadAvg = string(b)
		}
	}
	if len(req.Disks) > 0 {
		if b, err := json.Marshal(req.Disks); err == nil {
			m.Disks = b
		}
	}
	return c.repository.RecordMachineMetrics(ctx, m)
}

// MachineSessionLimit is the limit to send a machine's daemon, and the one
// that applies there.
func (c *controller) MachineSessionLimit(ctx context.Context, req entity.MachineSessionLimitRequest) (*entity.MachineSessionLimitResponse, error) {
	if req.MachineID == 0 || req.UserID == 0 {
		return nil, fmt.Errorf("invalid id")
	}
	m, err := c.repository.GetMachine(ctx, req.MachineID, req.UserID)
	if err != nil {
		return nil, err
	}
	applied, from := appliedLimit(m)
	return &entity.MachineSessionLimitResponse{Limit: sessionLimit(m), Applied: applied, From: from}, nil
}

func (c *controller) ListMachines(ctx context.Context, req entity.ListMachinesRequest) (*entity.ListMachinesResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	if uid == 0 {
		return nil, fmt.Errorf("invalid userID")
	}
	rows, err := c.repository.ListMachines(ctx, uid)
	if err != nil {
		return nil, err
	}

	// One query for every machine's count, not one per machine: a page with
	// twenty machines should not be twenty-one queries. A failure here loses
	// the counts and keeps the list — a machine list with no numbers on it is
	// still the page somebody asked for.
	counts, err := c.repository.CountLiveSessionsByUser(ctx, uid)
	if err != nil {
		counts = nil
	}

	number, err := c.repository.AgentTokenNumber(ctx, uid)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	out := make([]entity.MachineView, 0, len(rows))
	for _, m := range rows {
		out = append(out, c.machineView(m, now, counts[m.ID], number))
	}
	return &entity.ListMachinesResponse{Machines: out}, nil
}

func (c *controller) GetMachine(ctx context.Context, req entity.GetMachineRequest) (*entity.GetMachineResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || id == 0 {
		return nil, entity.ErrNotFound
	}
	m, err := c.repository.GetMachine(ctx, id, uid)
	if err != nil {
		return nil, err
	}
	counts, err := c.repository.CountLiveSessionsByUser(ctx, uid)
	if err != nil {
		if req.NeedSessions {
			return nil, err
		}
		counts = nil
	}
	number, err := c.repository.AgentTokenNumber(ctx, uid)
	if err != nil {
		return nil, err
	}
	return &entity.GetMachineResponse{Machine: c.machineView(m, time.Now(), counts[m.ID], number)}, nil
}

func (c *controller) CountRunningAgents(ctx context.Context, userID string) (int, error) {
	counts, err := c.repository.CountLiveSessionsByUser(ctx, monoflake.IDFromBase62(userID).Int64())
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range counts {
		n += c
	}
	return n, nil
}

// UpdateMachine renames a machine or flips its kill switch.
//
// Only the fields that were sent are written, over a machine that is still
// there. Without that, renaming a machine would silently re-enable one somebody
// had turned off, or bring back one somebody had removed.
func (c *controller) UpdateMachine(ctx context.Context, req entity.UpdateMachineRequest) (*entity.UpdateMachineResponse, error) {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || id == 0 {
		return nil, entity.ErrNotFound
	}

	if req.SetMaxSessions && req.MaxSessions != nil {
		if err := checkMaxSessions(*req.MaxSessions); err != nil {
			return nil, err
		}
	}

	m, err := c.repository.GetMachine(ctx, id, uid)
	if err != nil {
		return nil, err
	}
	limitWas := m.MaxSessions
	// Captured before the assignment below, because what is counted is the
	// transition and not the value: somebody disabling a machine that is
	// already disabled has not turned anything off, and counting it would
	// make the number mean "how often was this asked for" instead.
	wasEnabled := m.Enabled
	var changed []string
	if req.Name != nil {
		m.Name = trim(*req.Name, 128)
		changed = append(changed, "Name")
	}
	if req.Enabled != nil {
		m.Enabled = *req.Enabled
		changed = append(changed, "Enabled")
	}
	if req.SetMaxSessions {
		m.MaxSessions = req.MaxSessions
		changed = append(changed, "MaxSessions")
	}
	m.UpdatedAt = time.Now()

	updated, err := c.repository.UpdateMachine(ctx, m, changed...)
	if err != nil {
		return nil, err
	}
	// Whether it may run agents, and how many; a new name is content.
	e := auditedFor(ctx, audit.MachineSettingsUpdate, uid).Str("machine_id", monoflake.ID(updated.ID).String()).
		Bool("enabled", updated.Enabled).Bool("renamed", req.Name != nil)
	if updated.MaxSessions != nil {
		e = e.Int("max_sessions", *updated.MaxSessions)
	}
	e.Msg("machine settings changed")
	// A rename is not counted — it says nothing about whether machines are
	// being used. The kill switch is, in both directions.
	if req.Enabled != nil && wasEnabled != updated.Enabled {
		action := entity.ActionMachineEnable
		if !updated.Enabled {
			action = entity.ActionMachineDisable
			c.forgetMachine(updated.ID)
		}
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       action,
			UserID:       uid,
			ResourceType: entity.ResourceMachine,
			ResourceID:   updated.ID,
			Actor:        entity.ActorHuman,
		})
	}
	if req.SetMaxSessions && !sameLimit(limitWas, updated.MaxSessions) {
		c.emitEvent(ctx, entity.CRUDEvent{
			Action:       entity.ActionMachineSessionLimitSet,
			UserID:       uid,
			ResourceType: entity.ResourceMachine,
			ResourceID:   updated.ID,
			Actor:        entity.ActorHuman,
		})
	}
	// No count of sessions here: an update is a rename or a kill switch, and
	// the caller has the list page's numbers already.
	// The change is made: a number that cannot be read leaves only its mark
	// off this answer.
	number, _ := c.repository.AgentTokenNumber(ctx, uid)
	return &entity.UpdateMachineResponse{Machine: c.machineView(updated, time.Now(), 0, number)}, nil
}

// DeleteMachine removes a machine, which is how its token is revoked.
//
// The row going is what makes the token unusable: authentication is a lookup
// by token hash, and there is nothing left to find. Closing any socket it
// still holds is the caller's job — that lives in the process holding the
// registry, not in the database.
func (c *controller) DeleteMachine(ctx context.Context, req entity.DeleteMachineRequest) error {
	uid := monoflake.IDFromBase62(req.UserID).Int64()
	id := monoflake.IDFromBase62(req.MachineID).Int64()
	if uid == 0 || id == 0 {
		return entity.ErrNotFound
	}
	if err := c.repository.DeleteMachine(ctx, id, uid); err != nil {
		return err
	}
	c.forgetMachine(id)
	c.emitEvent(ctx, entity.CRUDEvent{
		Action:       entity.ActionMachineRemove,
		UserID:       uid,
		ResourceType: entity.ResourceMachine,
		ResourceID:   id,
		Actor:        entity.ActorHuman,
	})
	return nil
}

// forgetMachine tells what keeps a machine's terminal text that it is gone.
func (c *controller) forgetMachine(id int64) {
	if c.machineGone != nil {
		c.machineGone(id)
	}
}
