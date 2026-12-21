// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import "fmt"

// AccountImportMaxProblems is how many problems a refused import names; the
// rest are counted in one more line.
const AccountImportMaxProblems = 50

// AccountImportRefused is an import refused before anything was written:
// every problem the file has, or the account has with it, each a sentence
// for the person, in the file's order.
type AccountImportRefused struct {
	Problems []string
}

// Error names the first problem, and says when there are more.
func (e *AccountImportRefused) Error() string {
	if len(e.Problems) == 1 {
		return "This file cannot be imported: " + e.Problems[0]
	}
	return fmt.Sprintf("This file cannot be imported: %s (and %d more)", e.Problems[0], len(e.Problems)-1)
}

// AccountImported counts what an import brings in, or would.
type AccountImported struct {
	Workspaces int
	Tasks      int
	Messages   int
	Memories   int
	Presets    int
	PanoDocs   int
	Settings   int
}
