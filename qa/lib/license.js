// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// License keys for the run's server, which never end. They are signed with the
// published QA key, so only a server built with -tags agentrq_qa takes them
// (backend/internal/service/license/qakey.go); a release never is.

// Names this server's host, localhost: it holds.
export const goodKey = 'eyJhbGciOiJFZERTQSIsInR5cCI6IkpXVCJ9.eyJsaWNlbnNlIjp7InR5cGUiOiJjb21tZXJjaWFsIiwic2VydmVyTmFtZSI6ImxvY2FsaG9zdCIsImFkZG9ucyI6W119LCJzdWIiOiJRQSJ9.4z0aZE0DmreWSlGl1USgupWxFEchwNMof2Ja1-VINtgxR2SPU8VVghM4SfhazgO6D3idJvgOPvqJvBdJCgsXBg'

// Names other.example.com: the server takes it, and locks.
export const otherServerKey = 'eyJhbGciOiJFZERTQSIsInR5cCI6IkpXVCJ9.eyJsaWNlbnNlIjp7InR5cGUiOiJjb21tZXJjaWFsIiwic2VydmVyTmFtZSI6Im90aGVyLmV4YW1wbGUuY29tIiwiYWRkb25zIjpbXX0sInN1YiI6IlFBIn0.97MHraH3MCdd6cYSAlJ5Yb7u4WX6ghny5WlX8gJOWiG8xCceQpmU6nBLDqiGieRd026O6BlgFlxj3NEAi5jRBQ'
