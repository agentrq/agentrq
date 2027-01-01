//go:build !linux

// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package postgres

import (
	"syscall"
	"time"
)

// TCP_USER_TIMEOUT is Linux's: elsewhere the keepalives alone notice a dead
// peer, and only on a connection with nothing waiting to be acknowledged.
func setUserTimeout(syscall.RawConn, time.Duration) error { return nil }
