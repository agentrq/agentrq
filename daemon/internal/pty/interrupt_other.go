// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

//go:build !linux && !windows

package pty

// interrupt is Linux's way around a refused signal; there is none here.
func (s *session) interrupt() {}
