// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package addons links this repository's free add-ons into the server: each
// lives in addons/<name> and registers itself, through package addon, from
// an init function, once imported here. None is yet.
//
// A commercial add-on is imported from the commercial edition's entry, never
// here, so the open-source binary never links it. An add-on from another
// repository is imported from backend/cmd/server/addons_external.go, which
// is not tracked: see docs/ADDONS.md.
package addons
