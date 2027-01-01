// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package importfiles

import (
	"context"
	_ "embed"
	"fmt"
	"strings"
	"text/template"
	"time"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/service/linkedfile"
)

const endedSubject = "The files of your AgentRQ import"

var (
	//go:embed files_ended.txt.tmpl
	endedText  string
	endedEmail = template.Must(template.New("files").Parse(endedText))
)

// endedBody is the email's plain text: only a host and a name of a file, never
// its link.
func endedBody(now entity.AccountImportFilesNow) string {
	var body strings.Builder
	_ = endedEmail.Execute(&body, now) // strings and numbers: it cannot fail
	return body.String()
}

// Now is how far the files of an account's import are.
func (c *Fetcher) Now(ctx context.Context, userID, jobID int64) (entity.AccountImportFilesNow, error) {
	counts, err := c.Repository.AccountImportFilesNow(ctx, userID, jobID)
	if err != nil {
		return entity.AccountImportFilesNow{}, err
	}
	now := mapper.FromAccountImportFileCountModelsToEntity(counts)
	return now, c.name(ctx, userID, jobID, false, now.Failed)
}

// name says of each of failed why, and names its first files: with alone those
// of the job, else as Now counts.
func (c *Fetcher) name(ctx context.Context, userID, jobID int64, alone bool, failed []entity.AccountImportFilesFailed) (err error) {
	for i := range failed {
		f := &failed[i]
		f.Why = why(linkedfile.Reason(f.Reason))
		if f.Names, err = c.Repository.FailedImportFileNames(ctx, userID, jobID, alone, f.Host, f.Reason, entity.AccountImportMaxFileNames); err != nil {
			return err
		}
	}
	return nil
}

// Stop fetches no more files for an account. Those that are in stay.
func (c *Fetcher) Stop(ctx context.Context, userID int64) error {
	n, err := c.Repository.StopAccountImportFiles(ctx, userID, string(reasonStopped), time.Now().UTC())
	if err == nil && n > 0 {
		audit.SuccessFromContext(ctx, audit.AccountImportFileStop).Int64("files", n).Msg("the files of an import stopped")
	}
	return err
}

// why says r as the end of a sentence about files.
func why(r linkedfile.Reason) string {
	switch r {
	case linkedfile.BadLink:
		return "their links cannot be followed"
	case linkedfile.HostNotAllowed:
		return "this server no longer fetches files from there"
	case linkedfile.RedirectedAway:
		return "their links lead on to a server this one may not fetch files from"
	case linkedfile.NotFound:
		return "they are no longer there"
	case linkedfile.Refused:
		return "that server refused to give them"
	case linkedfile.TooLarge:
		return "they are larger than this server takes"
	case linkedfile.Unreachable:
		return "that server could not be reached"
	case linkedfile.BadAnswer:
		return "that server answered with an error"
	case reasonGone:
		return "what they belong to is no longer here"
	case reasonHere:
		return "their Pano doc has a file of that name, or as many as it can have"
	case reasonDayLimit:
		return fmt.Sprintf("an account gets up to %d MB of files a day here", entity.AccountImportFilesMaxMB)
	case reasonOtherSize:
		return "what that server sent was not the file"
	case reasonStopped:
		return "you stopped it"
	}
	return "it went wrong on this server"
}
