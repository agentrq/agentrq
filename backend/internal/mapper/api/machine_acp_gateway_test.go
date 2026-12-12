// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"testing"

	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/agentrq/agentrq/daemon/wire"
)

func TestFromAcpGatewayWireToMachineAcpGatewayView(t *testing.T) {
	got := FromAcpGatewayWireToMachineAcpGatewayView(wire.AcpGateway{Program: "/a", Default: "/b", Error: "c"})
	if want := (view.MachineAcpGateway{Program: "/a", Default: "/b", Error: "c"}); got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
