// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package extension is where an edition adds to the core server.
//
// Core reads the registry and never imports an edition: the commercial
// edition's entry file (cmd/server/commercial.go, built with -tags commercial)
// fills it before main runs. The open-source edition registers nothing, and an
// empty registry changes nothing core does and costs nothing on any path.
package extension

// OpenSource is the edition's name when none registers itself.
const OpenSource = "open-source"

// Registry is what an edition adds to the core server.
type Registry struct {
	edition string
}

var std Registry

// Default is the registry the server reads.
func Default() *Registry { return &std }

// SetEdition names the edition.
func (r *Registry) SetEdition(name string) { r.edition = name }

// Edition is the edition's name: OpenSource unless one was set.
func (r *Registry) Edition() string {
	if r.edition == "" {
		return OpenSource
	}
	return r.edition
}
