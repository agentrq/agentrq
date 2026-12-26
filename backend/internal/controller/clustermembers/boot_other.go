// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

//go:build !linux

package clustermembers

import "time"

// sinceBoot is not read here: a suspend is noticed at the next tick.
func sinceBoot() time.Duration { return 0 }
