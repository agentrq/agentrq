// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"crypto/rand"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

func (c *controller) Elsewhere(userID string) bool {
	account := monoflake.IDFromBase62(userID).Int64()
	return account > 0 && !c.owned.Owns(account)
}

// Offer never sends an owned account's event: its subscribers are here or
// nowhere.
func (c *controller) Offer(workspaceID int64, userID string, data []byte) {
	if !c.Elsewhere(userID) {
		return
	}
	c.enqueue(entity.ClusterNotice{Account: monoflake.IDFromBase62(userID).Int64(), Kind: entity.ClusterNoticeEvent, WorkspaceID: workspaceID, Event: data})
}

// RevokesMachine identifies changes every instance must apply, even after the account moves.
func RevokesMachine(ev entity.CRUDEvent) bool {
	return ev.ResourceType == entity.ResourceMachine && (ev.Action == entity.ActionMachineDisable || ev.Action == entity.ActionMachineRemove)
}

// offerCRUD sends revocations everywhere and other changes to the owner.
func (c *controller) offerCRUD(ev entity.CRUDEvent) {
	defer recovery.Log("[cluster] sending a change on")
	read := ev.ResourceType == entity.ResourceTask || ev.ResourceType == entity.ResourceMessage || ev.Action == entity.ActionWorkspaceDelete || ev.Action == entity.ActionWorkspaceMove
	if ev.UserID <= 0 || (!RevokesMachine(ev) && (!read || c.owned.Owns(ev.UserID))) {
		return
	}
	c.enqueue(entity.ClusterNotice{Account: ev.UserID, Kind: entity.ClusterNoticeCRUD, CRUD: ev})
}

// enqueue gives n an id of its own and this instance as its origin, and
// queues it, or drops it if its queue is full. It returns the id.
func (c *controller) enqueue(n entity.ClusterNotice) string {
	n.ID, n.Origin = rand.Text(), c.origin
	select {
	case c.queues[queueOf(n.Account)] <- n:
	default:
		c.metrics.Notice(n.Kind, DroppedOverflow)
	}
	return n.ID
}

// queueOf picks an account's queue. Not account%workers: an id's low bits
// are the node that made it, so every account made on one node would share
// one worker. A Fibonacci hash spreads every bit into the top ones, which
// pick it (for up to 16 workers).
func queueOf(account int64) int {
	h := uint64(account) * 0x9E3779B97F4A7C15
	return int((h >> 60) % workers)
}
