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
// When there are more than AccountImportMaxProblems, the last line counts
// the Dropped rest.
type AccountImportRefused struct {
	Problems []string
	Dropped  int
}

// Error names the first problem, and says how many more there are.
func (e *AccountImportRefused) Error() string {
	more := len(e.Problems) - 1 + e.Dropped
	if e.Dropped > 0 {
		// The line that counts them is not one of them.
		more--
	}
	if more == 0 {
		return "This file cannot be imported: " + e.Problems[0]
	}
	return fmt.Sprintf("This file cannot be imported: %s (and %d more)", e.Problems[0], more)
}

// AccountImported counts what an import brings in, or would.
type AccountImported struct {
	Workspaces int `json:"workspaces"`
	Tasks      int `json:"tasks"`
	Messages   int `json:"messages"`
	Memories   int `json:"memories"`
	Presets    int `json:"presets"`
	PanoDocs   int `json:"panoDocs"`
	Settings   int `json:"settings"`
	// Unchanged counts the records left as they are: older than the file
	// the account imported last, or already the account's.
	Unchanged int `json:"unchanged"`
	// Skipped says of each record left out that the person should know of
	// why, up to AccountImportMaxProblems, then how many more.
	Skipped []string `json:"skipped,omitempty"`
}
