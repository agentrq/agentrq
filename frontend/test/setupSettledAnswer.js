// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// A mounted card takes an answer at once in tests; useSettledAnswer's own set
// the wait back.
import { settle } from '../src/composables/useSettledAnswer'

settle.ms = 0
