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
	"time"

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
			want := "see\n[File not downloaded: \"plan.doc\" is kept outside Slack] " + elsewhere.URL + "/plan"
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
	want := "see\n[File not downloaded: \"big.zip\" is over 4 MB] https://team.slack.com/files/big" +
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
	want := "see\n[File not downloaded: \"slow.bin\" could not be downloaded] https://team.slack.com/files/slow"
	if got.Text != want || len(got.Attachments) != 0 {
		t.Errorf("text %q, %d attachments; want %q", got.Text, len(got.Attachments), want)
	}
}

// Every file that did not arrive is named, one with no download address too,
// and so are all of them when the bot's token cannot be read.
func TestNoFileIsDroppedUnsaid(t *testing.T) {
	const want = "see\n[File not downloaded: \"a.txt\" could not be downloaded] https://team.slack.com/files/a" +
		"\n[File not downloaded: \"b.txt\" could not be downloaded]"
	files := []SlackFile{
		{ID: "F1", Name: "a.txt", Permalink: "https://team.slack.com/files/a"},
		{ID: "F2", Name: "b.txt"},
	}
	f := newFlowFixture(t)
	if got := replyOfFiles(t, f, files...); got.Text != want || len(f.slack.downloads) != 0 {
		t.Errorf("no address: %q, asked %v", got.Text, f.slack.downloads)
	}

	f = newFlowFixture(t)
	files[0].URLPrivateDownload, files[1].URLPrivateDownload = "a", "b"
	var got entity.ReplyToTaskRequest
	f.crud.replyToTaskFunc = func(_ context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		got = req
		return &entity.ReplyToTaskResponse{}, nil
	}
	f.expectMentionThread(undecryptableLink(42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	if err := f.controller().HandleSlackEvent(context.Background(), mention("see", "1.1", files...)); err != nil {
		t.Fatal(err)
	}
	if got.Text != want || len(f.slack.downloads) != 0 {
		t.Errorf("no token: %q, asked %v", got.Text, f.slack.downloads)
	}
}

// The files of one message share a time limit: those it does not reach are
// named, and the message is not held for each in turn.
func TestTheFilesOfAMessageShareOneTimeLimit(t *testing.T) {
	defer func(was time.Duration) { filesTimeout = was }(filesTimeout)
	if filesTimeout != time.Minute {
		t.Errorf("the limit is %v", filesTimeout)
	}
	filesTimeout = 50 * time.Millisecond
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"ok": "hello"}
	f.slack.stuck = map[string]bool{"stuck": true}
	got := replyOfFiles(t, f,
		SlackFile{ID: "F1", Name: "a.txt", URLPrivateDownload: "ok"},
		SlackFile{ID: "F2", Name: "b.txt", URLPrivateDownload: "stuck"},
		SlackFile{ID: "F3", Name: "c.txt", URLPrivateDownload: "ok"},
	)
	want := "see\n[File not downloaded: \"b.txt\" could not be downloaded]\n[File not downloaded: \"c.txt\" could not be downloaded]"
	if got.Text != want || len(got.Attachments) != 1 {
		t.Errorf("text %q, %d attachments", got.Text, len(got.Attachments))
	}
}

// The address of a file kept outside Slack is written only when it is a web
// address, as parsed: it cannot pass for more of the message.
func TestOnlyAWebAddressIsWritten(t *testing.T) {
	for address, link := range map[string]string{
		"https://example.com/a b?q=] [x#y z":                 " https://example.com/a%20b?q=]%20[x#y%20z",
		"http://example.com/a":                               " http://example.com/a",
		"javascript:alert(1)":                                "",
		"file:///etc/passwd":                                 "",
		"https:relative":                                     "",
		"https://example.com/\n[x]":                          "",
		"just words] and more":                               "",
		"https://example.com/?q=\u2028[x]\u0085\u00a0\u3000": " https://example.com/?q=%E2%80%A8[x]%C2%85%C2%A0%E3%80%80",
	} {
		f := newFlowFixture(t)
		got := replyOfFiles(t, f, SlackFile{ID: "F1", Name: "x", IsExternal: true, URLPrivate: address})
		if want := "see\n[File not downloaded: \"x\" is kept outside Slack]" + link; got.Text != want {
			t.Errorf("%q: %q, want %q", address, got.Text, want)
		}
	}
}
