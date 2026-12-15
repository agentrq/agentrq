// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusterstatus answers how cluster mode stands on this instance,
// for the admin's read-only view: this instance, the live instances, and
// the settings in effect. It is built only in cluster mode.
package clusterstatus

import (
	"context"
	"fmt"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// ErrInstances is a read of the live instances that failed; the cause follows.
const ErrInstances err = "cluster: the live instances"

// Lease is the node this instance holds in the database.
type Lease interface {
	Lease() entity.ClusterNodeLease
}

// Instances reads the instances that beat within the live window.
type Instances func(ctx context.Context) (entity.ClusterInstances, error)

// Controller answers the status.
type Controller interface {
	Status(ctx context.Context) (*entity.ClusterStatus, error)
}

// Params sets up the status. Only whether the secrets are set comes in,
// so no secret ever reaches the view.
type Params struct {
	// Self is this instance as set up at start; its Lease is read from Lease.
	Self entity.ClusterSelf
	// Lease is nil when this instance holds no node in the database.
	Lease Lease
	// Instances is nil when there is no live list to read.
	Instances         Instances
	SecretSet         bool
	SecretPreviousSet bool
	// TrustedProxies is network.trustedProxies, comma-separated.
	TrustedProxies string
	Stores         []entity.ClusterStore
}

type controller struct {
	self      entity.ClusterSelf
	lease     Lease
	instances Instances
	settings  entity.ClusterSettings
}

// New returns the status.
func New(p Params) Controller {
	settings := entity.ClusterSettings{SecretSet: p.SecretSet, SecretPreviousSet: p.SecretPreviousSet, Stores: p.Stores}
	for _, s := range strings.Split(p.TrustedProxies, ",") {
		if s = strings.TrimSpace(s); s != "" {
			settings.TrustedProxies = append(settings.TrustedProxies, s)
		}
	}
	self := p.Self
	self.Lease = nil
	return &controller{self: self, lease: p.Lease, instances: p.Instances, settings: settings}
}

func (c *controller) Status(ctx context.Context) (*entity.ClusterStatus, error) {
	out := &entity.ClusterStatus{Self: c.self, Settings: c.settings}
	if c.lease != nil {
		l := c.lease.Lease()
		out.Self.Lease = &l
	}
	if c.instances == nil {
		return out, nil
	}
	v, err := c.instances(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInstances, err)
	}
	out.Now = v.Now
	for _, i := range v.Instances {
		out.Instances = append(out.Instances, entity.ClusterInstanceStatus{ClusterInstance: i, Self: i.ID == c.self.InstanceID})
	}
	return out, nil
}
