// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusternotify

import (
	"github.com/agentrq/agentrq/backend/internal/service/clustermetrics"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
)

// The cluster's metrics count for the notifier, and the bus forwards to it.
var (
	_ Metrics            = (*clustermetrics.Metrics)(nil)
	_ eventbus.Forwarder = Controller(nil)
)
