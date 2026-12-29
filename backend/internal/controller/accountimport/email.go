// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	_ "embed"
	"fmt"
	"strings"
	"text/template"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

const (
	doneSubject   = "Your AgentRQ import is done"
	failedSubject = "Your AgentRQ import failed"
)

type emailTemplate = *template.Template

var (
	//go:embed import_done.txt.tmpl
	doneText string
	//go:embed import_refused.txt.tmpl
	refusedText string
	//go:embed import_failed.txt.tmpl
	failedText string

	doneTemplate    = template.Must(template.New("importDone").Funcs(template.FuncMap{"counts": countLines}).Parse(doneText))
	refusedTemplate = template.Must(template.New("importRefused").Parse(refusedText))
	failedTemplate  = template.Must(template.New("importFailed").Parse(failedText))
)

// countLines are what an import brought in, a line each.
func countLines(n entity.AccountImported) []string {
	lines := []string{
		fmt.Sprintf("Workspaces: %d", n.Workspaces),
		fmt.Sprintf("Tasks: %d", n.Tasks),
		fmt.Sprintf("Messages: %d", n.Messages),
		fmt.Sprintf("Memories: %d", n.Memories),
		fmt.Sprintf("Presets: %d", n.Presets),
		fmt.Sprintf("Pano docs: %d", n.PanoDocs),
		fmt.Sprintf("Settings: %d", n.Settings),
		fmt.Sprintf("Events: %d", n.Events),
		fmt.Sprintf("Triggers: %d", n.Triggers),
		fmt.Sprintf("Workflows: %d", n.Workflows),
		fmt.Sprintf("Skills: %d", n.Skills),
	}
	for _, a := range n.AddOns {
		lines = append(lines, fmt.Sprintf("%s: %d", a.Label, a.Count))
	}
	return lines
}

// render is t's plain text about r.
func render(t emailTemplate, r entity.AccountImportResult) string {
	var body strings.Builder
	_ = t.Execute(&body, r) // strings and numbers: it cannot fail
	return body.String()
}
