// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package model maps between the database models (data/model) and the
// entities (data/entity) controllers work in. Only controllers call it, on
// their way to and from the repository: a handler never sees a model.
package model
