// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The open-source edition's registry: it adds nothing. `@edition` resolves
// here unless VITE_EDITION is `commercial` (edition.vite.js); src/edition.js
// gives every slot its empty value.
export default { edition: 'open-source' };
