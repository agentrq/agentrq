// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package idgen

import (
	"fmt"
	"time"

	"github.com/mustafaturan/monoflake"
)

type Service interface {
	NextID() int64
}

type service struct {
	mf *monoflake.MonoFlake
}

// New returns a generator for nodeID, which must be below MaxNodes: monoflake
// keeps only its low 10 bits, so node 1025 would quietly mint node 1's ids.
// The error says 1-1023 because a configured 0 means unset.
func New(nodeID uint16) (Service, error) {
	if nodeID >= MaxNodes {
		return nil, fmt.Errorf("node %d is out of range: it must be 1-%d", nodeID, MaxNodes-1)
	}
	mf, err := monoflake.New(nodeID)
	if err != nil {
		return nil, err
	}
	return &service{mf: mf}, nil
}

func (s *service) NextID() int64 {
	return s.mf.Next().Int64()
}

// epoch is the time monoflake counts an id's milliseconds from: its own,
// which New keeps, so every server's ids tell their time alike.
var epoch = time.Unix(1717200000, 0).UTC()

// Inception is when AgentRQ began: no id of its was made before.
var Inception = time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)

// Time is when id was made, to the millisecond, by any server's generator.
func Time(id int64) time.Time {
	return epoch.Add(time.Duration(monoflake.ID(id).Since()) * time.Millisecond)
}

// Made is whether id is one a generator of AgentRQ's could have made by
// until: positive, and made from Inception to until. Every node and
// sequence is one a generator makes.
func Made(id int64, until time.Time) bool {
	if id <= 0 {
		return false
	}
	t := Time(id)
	return !t.Before(Inception) && !t.After(until)
}
