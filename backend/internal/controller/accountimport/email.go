// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	_ "embed"
	"fmt"
	"strings"
	"text/template"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// endEmail is what a person gets once their import ended.
type endEmail struct {
	subject string
	// account and file are its text, for an account's import and for one of an
	// add-on's file.
	account, file *template.Template
}

var (
	//go:embed import_done.txt.tmpl
	doneText string
	//go:embed import_refused.txt.tmpl
	refusedText string
	//go:embed import_failed.txt.tmpl
	failedText string
	//go:embed file_done.txt.tmpl
	fileDoneText string
	//go:embed file_refused.txt.tmpl
	fileRefusedText string
	//go:embed file_failed.txt.tmpl
	fileFailedText string

	doneEmail    = endEmail{"Your AgentRQ import is done", emailText(doneText), emailText(fileDoneText)}
	refusedEmail = endEmail{failedSubject, emailText(refusedText), emailText(fileRefusedText)}
	failedEmail  = endEmail{failedSubject, emailText(failedText), emailText(fileFailedText)}
)

const failedSubject = "Your AgentRQ import failed"

func emailText(text string) *template.Template {
	return template.Must(template.New("import").Funcs(template.FuncMap{"counts": countLines}).Parse(text))
}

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

// render is the email's plain text about j, a file with those names.
func (e *endEmail) render(j entity.AccountImportJob, names entity.DataFileNames) string {
	t := e.account
	if j.Kind != addon.AccountFileKind {
		t = e.file
	}
	var body strings.Builder
	_ = t.Execute(&body, struct {
		entity.AccountImportResult
		File entity.DataFileNames
	}{j.AccountImportResult, names}) // strings and numbers: it cannot fail
	return body.String()
}
