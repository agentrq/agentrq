// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package hosts

// ErrBaseURLRegion is an app.baseUrl at another region's host: sign-ins
// would come back to that server.
const ErrBaseURLRegion err = "is another region's address: set this region's own, or leave it empty"

type err string

func (e err) Error() string { return string(e) }
