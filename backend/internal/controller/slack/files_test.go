// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/golang/mock/gomock"
)

// replyOfFiles is the reply a mention with these files leaves on its task.
func replyOfFiles(t *testing.T, f *flowFixture, files ...SlackFile) entity.ReplyToTaskRequest {
	t.Helper()
	var got entity.ReplyToTaskRequest
	f.crud.replyToTaskFunc = func(_ context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		got = req
		return &entity.ReplyToTaskResponse{}, nil
	}
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	if err := f.controller().HandleSlackEvent(context.Background(), mention("see", "1.1", files...)); err != nil {
		t.Fatalf("HandleSlackEvent: %v", err)
	}
	return got
}

// A file kept outside Slack is not fetched, whatever it says its address is:
// the message says so and keeps the link.
func TestAnExternalFileIsNotDownloadedAndTheMessageSaysSo(t *testing.T) {
	var asked atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	defer elsewhere.Close()
	for name, file := range map[string]SlackFile{
		"is_external":   {IsExternal: true},
		"external mode": {Mode: "external"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			file.ID, file.Name = "F1", "plan.doc"
			file.URLPrivate, file.URLPrivateDownload = elsewhere.URL+"/plan", elsewhere.URL+"/plan"
			got := replyOfFiles(t, f, file)
			want := "see\n[File not downloaded: \"plan.doc\" is kept outside Slack: " + elsewhere.URL + "/plan]"
			if got.Text != want || len(got.Attachments) != 0 {
				t.Errorf("text %q, %d attachments; want %q and none", got.Text, len(got.Attachments), want)
			}
			if !strings.Contains(f.mcp.pushed, "kept outside Slack") {
				t.Errorf("the agent was told %q", f.mcp.pushed)
			}
			if asked.Load() != 0 || len(f.slack.downloads) != 0 {
				t.Errorf("the address was asked %d times, the service %v", asked.Load(), f.slack.downloads)
			}
		})
	}
}

// A file too large, or at an address that is not Slack's, is left and named,
// and the others and the message still arrive.
func TestAFileThatIsLeftDoesNotStopTheMessage(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"ok": "hello"}
	f.slack.fileErrs = map[string]error{"big": slacksvc.ErrFileTooLarge, "odd": slacksvc.ErrNotFileHost}
	got := replyOfFiles(t, f,
		SlackFile{ID: "F1", Name: "big.zip", URLPrivateDownload: "big", Permalink: "https://team.slack.com/files/big"},
		SlackFile{ID: "F2", Name: "odd\n.txt", URLPrivateDownload: "odd"},
		SlackFile{ID: "F3", Name: "a.txt", MimeType: "text/plain", URLPrivateDownload: "ok"},
	)
	want := "see\n[File not downloaded: \"big.zip\" is over 4 MB: https://team.slack.com/files/big]" +
		"\n[File not downloaded: \"odd\\n.txt\" has an address that is not Slack's]"
	if got.Text != want {
		t.Errorf("text %q, want %q", got.Text, want)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Filename != "a.txt" || got.Attachments[0].Data != "aGVsbG8=" {
		t.Errorf("attachments %+v", got.Attachments)
	}
	if len(f.slack.downloads) != 3 || f.slack.downloads[2] != "xoxb-bot ok 4194304" {
		t.Errorf("downloads %q", f.slack.downloads)
	}
}

// A file that was not got, as one Slack refuses or one too slow, is named:
// a message of files alone does not arrive empty.
func TestAFileThatCannotBeDownloadedIsNamed(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.fileErrs = map[string]error{"slow": context.DeadlineExceeded}
	got := replyOfFiles(t, f, SlackFile{ID: "F1", Name: "slow.bin", URLPrivateDownload: "slow", Permalink: "https://team.slack.com/files/slow"})
	want := "see\n[File not downloaded: \"slow.bin\" could not be downloaded: https://team.slack.com/files/slow]"
	if got.Text != want || len(got.Attachments) != 0 {
		t.Errorf("text %q, %d attachments; want %q", got.Text, len(got.Attachments), want)
	}
}
