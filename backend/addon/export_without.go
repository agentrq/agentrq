// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import "context"

type exportWithout struct{}

// WithExportWithout is how the server tells the exports it runs with ctx what
// ExportWithout answers.
func WithExportWithout(ctx context.Context, addOns []string) context.Context {
	return context.WithValue(ctx, exportWithout{}, addOns)
}

// ExportWithout names the add-ons whose data the server's admin lets into no
// file, such as "projects". AccountData.Export and DataFile.Export leave out
// what of theirs they hold, and what cannot be without it; DataFile.Export and
// ExportNotes say so. These add-ons are not asked for an account's section or
// notes themselves.
func ExportWithout(ctx context.Context) []string {
	names, _ := ctx.Value(exportWithout{}).([]string)
	return names
}
