// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package accountids reads an account id from outside the database, such as
// a token's subject, as the account's id now: root's was another one before
// it became rootaccount.ID.
package accountids

import (
	"context"
	"time"

	"github.com/mustafaturan/monoflake"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
)

// Repository reads the record of the accounts' id resets.
type Repository interface {
	ListAccountIDResets(ctx context.Context, since time.Time) ([]model.AccountIDReset, error)
}

// Controller maps an account's former id to its id now. An id with no reset
// on record, a made-up one included, is answered as it is.
type Controller interface {
	// Current is the id now of the account that has, or had, id.
	Current(id int64) int64
	// CurrentBase62 is Current for an id in base62, as a token's subject is.
	CurrentBase62(id string) string
	// Former are the ids the account id had before.
	Former(id int64) []int64
	// All are every former id on record, oldest reset first.
	All() []entity.FormerAccount
}

type controller struct {
	current map[int64]int64
	base62  map[string]string
	all     []entity.FormerAccount
}

// Load reads the record once: a reset happens only as a server starts,
// before this.
func Load(ctx context.Context, repo Repository) (Controller, error) {
	resets, err := repo.ListAccountIDResets(ctx, time.Time{})
	if err != nil {
		return nil, err
	}
	c := &controller{current: map[int64]int64{}, base62: map[string]string{}}
	for _, r := range resets {
		c.current[r.OldID] = r.NewID
		c.base62[monoflake.ID(r.OldID).String()] = monoflake.ID(r.NewID).String()
		c.all = append(c.all, mapper.FromAccountIDResetModelToFormerAccountEntity(r))
	}
	return c, nil
}

func (c *controller) Current(id int64) int64 {
	if now, ok := c.current[id]; ok {
		return now
	}
	return id
}

func (c *controller) CurrentBase62(id string) string {
	if now, ok := c.base62[id]; ok {
		return now
	}
	return id
}

func (c *controller) Former(id int64) []int64 {
	var ids []int64
	for _, f := range c.all {
		if f.Account == id {
			ids = append(ids, f.Former)
		}
	}
	return ids
}

func (c *controller) All() []entity.FormerAccount { return c.all }
