// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build !linux

package bootclock

import "time"

// Since is not read here, and is always 0: a suspend is left to the caller's
// other clocks.
func Since() time.Duration { return 0 }
