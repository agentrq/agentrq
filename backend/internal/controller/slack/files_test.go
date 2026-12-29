// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	slacksvc "github.com/agentrq/agentrq/backend/internal/service/slack"
	"github.com/golang/mock/gomock"
	"github.com/mustafaturan/monoflake"
	slackapi "github.com/slack-go/slack"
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
	want := "see\n[File not downloaded: \"big.zip\" would exceed the 4 MiB limit for this message] https://team.slack.com/files/big" +
		"\n[File not downloaded: \"odd\\n.txt\" has an address that is not Slack's]"
	if got.Text != want {
		t.Errorf("text %q, want %q", got.Text, want)
	}
	if len(got.Attachments) != 1 || got.Attachments[0].Filename != "a.txt" || got.Attachments[0].Raw == nil || string(*got.Attachments[0].Raw) != "hello" {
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

// A file of a channel shared with another organisation comes with its id
// alone: Slack is asked for the rest.
func TestAFileNamedByIDAloneIsAskedFor(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"a": "hello"}
	f.slack.infos = map[string]slacksvc.File{
		"F1": {Name: "a.txt", MimeType: "text/plain", URLPrivateDownload: "a"},
		"F2": {Name: "plan.doc", Mode: "external", URLPrivate: "https://docs.example.com/plan"},
	}
	got := replyOfFiles(t, f, SlackFile{ID: "F1"}, SlackFile{ID: "F2"})
	want := "see\n[File not downloaded: \"plan.doc\" is kept outside Slack] https://docs.example.com/plan"
	if got.Text != want || len(got.Attachments) != 1 || got.Attachments[0].Filename != "a.txt" || got.Attachments[0].MimeType != "text/plain" {
		t.Errorf("text %q, attachments %+v", got.Text, got.Attachments)
	}
	if !slices.Equal(f.slack.infoAsked, []string{"xoxb-bot F1", "xoxb-bot F2"}) || len(f.slack.replies) != 0 {
		t.Errorf("asked %v, posted %v", f.slack.infoAsked, f.slack.replies)
	}
}

// A token that may not read files is asked about one file, and the thread is
// told how to connect Slack again, once.
func TestAThreadIsToldOnceThatFilesNeedSlackConnectedAgain(t *testing.T) {
	for name, files := range map[string][]SlackFile{
		"a download refused": {{ID: "F1", Name: "a.txt", URLPrivateDownload: "a"}, {ID: "F2", Name: "b.txt", URLPrivateDownload: "b"}},
		"no address given":   {{ID: "F1", Name: "a.txt"}, {ID: "F2", Name: "b.txt"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.slack.fileErrs = map[string]error{"a": errors.New("redirected"), "b": errors.New("redirected")}
			f.slack.infoErr = slacksvc.ErrNoFileAccess
			gomock.InOrder(
				f.repo.EXPECT().ClaimSlackFilesNotice(gomock.Any(), int64(9)).Return(true, nil),
				f.repo.EXPECT().ClaimSlackFilesNotice(gomock.Any(), int64(9)).Return(false, nil),
			)
			want := "see\n[File not downloaded: \"a.txt\" could not be downloaded]\n[File not downloaded: \"b.txt\" could not be downloaded]"
			var got entity.ReplyToTaskRequest
			f.crud.replyToTaskFunc = func(_ context.Context, req entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
				got = req
				return &entity.ReplyToTaskResponse{}, nil
			}
			f.repo.EXPECT().GetSlackTaskThreadByChannel(gomock.Any(), "C1", "1.1").
				Return(model.SlackTaskThread{TaskID: 9, WorkspaceID: 42, SlackChannelID: "C1", ThreadTS: "1.1"}, nil).Times(2)
			f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(authorizedLink(t, 42), nil).Times(2)
			f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil).Times(2)
			for range 2 {
				if err := f.controller().HandleSlackEvent(context.Background(), mention("see", "1.1", files...)); err != nil {
					t.Fatal(err)
				}
				if got.Text != want {
					t.Errorf("text %q, want %q", got.Text, want)
				}
			}
			if !slices.Equal(f.slack.infoAsked, []string{"xoxb-bot F1", "xoxb-bot F1"}) {
				t.Errorf("asked %v", f.slack.infoAsked)
			}
			if len(f.slack.replies) != 1 {
				t.Fatalf("posted %v", f.slack.replies)
			}
			said := f.slack.replies[0]
			for _, part := range []string{"C1/1.1 ", "permission to read files", "/workspaces/" + monoflake.ID(42).String() + "/settings?tab=slack|", "Add to Slack again"} {
				if !strings.Contains(said, part) {
					t.Errorf("posted %q, without %q", said, part)
				}
			}
		})
	}
}

// A file that fails for another reason, or a note that cannot be written,
// posts nothing; a message that cannot be posted stops nothing.
func TestNothingMoreIsSaidOfFiles(t *testing.T) {
	file := SlackFile{ID: "F1", Name: "a.txt", URLPrivateDownload: "a"}
	for name, tc := range map[string]struct {
		infoErr, claimErr, postErr, releaseErr error
		posts                                  int
		kept                                   bool // Slack may have the notice
	}{
		"another failure":          {infoErr: errors.New("ratelimited")},
		"the note not written":     {infoErr: slacksvc.ErrNoFileAccess, claimErr: errors.New("db down")},
		"the message not taken":    {infoErr: slacksvc.ErrNoFileAccess, postErr: slackapi.SlackErrorResponse{Err: "not_in_channel"}, posts: 1},
		"nor the claim given back": {infoErr: slacksvc.ErrNoFileAccess, postErr: &slackapi.RateLimitedError{}, releaseErr: errors.New("db down"), posts: 1},
		"no answer to the post":    {infoErr: slacksvc.ErrNoFileAccess, postErr: context.DeadlineExceeded, posts: 1, kept: true},
		"broken part way":          {infoErr: slacksvc.ErrNoFileAccess, postErr: slackapi.SlackErrorResponse{Err: "internal_error"}, posts: 1, kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFlowFixture(t)
			f.slack.fileErrs = map[string]error{"a": errors.New("redirected")}
			f.slack.infoErr, f.slack.replyErr = tc.infoErr, []error{tc.postErr}
			if tc.infoErr == slacksvc.ErrNoFileAccess {
				f.repo.EXPECT().ClaimSlackFilesNotice(gomock.Any(), int64(9)).Return(tc.claimErr == nil, tc.claimErr)
			}
			if tc.postErr != nil && !tc.kept { // what was not said may be said again
				f.repo.EXPECT().ReleaseSlackFilesNotice(gomock.Any(), int64(9)).Return(tc.releaseErr)
			}
			if got := replyOfFiles(t, f, file); !strings.Contains(got.Text, "could not be downloaded") {
				t.Errorf("text %q", got.Text)
			}
			if len(f.slack.replies) != tc.posts {
				t.Errorf("posted %v", f.slack.replies)
			}
		})
	}
}

func TestConnectingAsksToReadFiles(t *testing.T) {
	if !slices.Contains(strings.Split(botScopes, ","), "files:read") {
		t.Errorf("scopes %q", botScopes)
	}
}

// Connecting a connected workspace again names its team or organisation, so
// that another one is not picked by mistake.
func TestConnectingAgainNamesTheTeam(t *testing.T) {
	for team, want := range map[string]string{"T1": "&team=T1", "E1": "&team=E1", "": ""} {
		f := newFlowFixture(t)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, team), nil)
		cfg, err := f.controller().GetWorkspaceSlackConfig(context.Background(), 42, "user")
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.AuthURL; strings.Contains(got, "&team=") != (want != "") || !strings.HasSuffix(got, want) {
			t.Errorf("team %q: %s", team, got)
		}
	}
}

// A file that comes with its id alone and cannot be looked up is still listed.
func TestAnUnnamedFileThatIsLeftIsStillListed(t *testing.T) {
	f := newFlowFixture(t)
	got := replyOfFiles(t, f, SlackFile{ID: "F1"})
	if want := "see\n[File not downloaded: \"unnamed file\" could not be downloaded]"; got.Text != want {
		t.Errorf("text %q, want %q", got.Text, want)
	}
}

// A moved task's thread is answered through the link its account still has on
// the channel: it is that workspace's settings the notice points at.
func TestTheFilesNoticeNamesTheWorkspaceWhoseTokenCouldNotRead(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.infoErr = slacksvc.ErrNoFileAccess
	f.repo.EXPECT().ClaimSlackFilesNotice(gomock.Any(), int64(9)).Return(true, nil)
	f.controller().askToReconnect(context.Background(), model.SlackTaskThread{TaskID: 9, WorkspaceID: 42, SlackChannelID: "C1", ThreadTS: "1.1"}, 43, "xoxb")
	if len(f.slack.replies) != 1 || !strings.Contains(f.slack.replies[0], "/workspaces/"+monoflake.ID(43).String()+"/settings") {
		t.Errorf("posted %v", f.slack.replies)
	}
}

// A connected workspace is not moved to a team that cannot see its channel,
// also from a link an older release saved without its team: nothing is saved,
// and no token is ended, as another workspace may be connecting that team.
func TestAddingToATeamThatCannotSeeTheChannelChangesNothing(t *testing.T) {
	for _, from := range []string{"T0", ""} {
		f := newFlowFixture(t)
		f.spends()
		f.slack.checkErr = errors.New("slack: channel_not_found")
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, from), nil)
		err := f.controller().ConnectWorkspace(context.Background(), connect42)
		if !errors.Is(err, entity.ErrSlackConnectOtherTeam) {
			t.Fatalf("from %q: err = %v", from, err)
		}
		if len(f.slack.creates) != 0 || !slices.Equal(f.slack.checked, []string{"C1"}) || len(f.slack.ended) != 0 {
			t.Errorf("from %q: creates %v, asked %v, ended %v", from, f.slack.creates, f.slack.checked, f.slack.ended)
		}
	}
}

var errMissingScope = errors.New("slack: conversation info of C1: missing_scope")

// A channel Slack does not find, or does not let the new bot read, is another
// team's. A check that fails says to try again.
func TestAddingAgainWhenTheChannelCannotBeChecked(t *testing.T) {
	for _, tc := range []struct {
		name  string
		asked error
		want  error
	}{
		{"Slack does not answer", context.DeadlineExceeded, entity.ErrSlackConnectFailed},
		{"a channel it may not read", errMissingScope, entity.ErrSlackConnectOtherTeam},
	} {
		f := newFlowFixture(t)
		f.spends()
		f.slack.checkErr = tc.asked
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(teamLink(t, 42, "T0"), nil)
		if err := f.controller().ConnectWorkspace(context.Background(), connect42); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", tc.name, err)
		}
		if len(f.slack.creates) != 0 || len(f.slack.ended) != 0 {
			t.Errorf("%s: made %v, ended %v", tc.name, f.slack.creates, f.slack.ended)
		}
	}
}

// A link that cannot be read is not taken for none: the channel stays.
func TestAddingAgainWithoutReadingTheLinkMakesNoChannel(t *testing.T) {
	f := newFlowFixture(t)
	f.spends()
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(model.SlackWorkspaceLink{}, errAsk)
	if err := f.controller().ConnectWorkspace(context.Background(), connect42); !errors.Is(err, errAsk) {
		t.Errorf("err = %v", err)
	}
	if len(f.slack.creates) != 0 {
		t.Errorf("made %v", f.slack.creates)
	}
}

// The notice is posted after the reply reached the task, so a Slack that does
// not answer it holds none of the reply back.
func TestTheFilesNoticeFollowsTheReply(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.fileErrs = map[string]error{"a": errors.New("redirected")}
	f.slack.infoErr = slacksvc.ErrNoFileAccess
	postedFirst := -1
	f.crud.replyToTaskFunc = func(context.Context, entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
		postedFirst = len(f.slack.replies)
		return &entity.ReplyToTaskResponse{}, nil
	}
	f.expectMentionThread(authorizedLink(t, 42), nil)
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, UserID: 100}, nil)
	f.repo.EXPECT().ClaimSlackFilesNotice(gomock.Any(), int64(9)).Return(true, nil)
	file := SlackFile{ID: "F1", Name: "a.txt", URLPrivateDownload: "a"}
	if err := f.controller().HandleSlackEvent(context.Background(), mention("see", "1.1", file)); err != nil {
		t.Fatal(err)
	}
	if postedFirst != 0 || len(f.slack.replies) != 1 {
		t.Errorf("posted %d before the reply, %d in all", postedFirst, len(f.slack.replies))
	}
}

// Slack takes its time between reading the link and saving it: one
// disconnected, or changed, in that time is not put back.
func TestAddingAgainPutsNothingBackOverAChangeMadeMeanwhile(t *testing.T) {
	for name, botUser := range map[string]string{"the same team": "", "another team": "T0"} {
		f := newFlowFixture(t)
		f.spends()
		f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
		link := teamLink(t, 42, cmp.Or(botUser, "T1"))
		f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
		f.repo.EXPECT().ReplaceSlackWorkspaceLink(gomock.Any(), gomock.Any(), link).Return(false, base.ErrNotFound)
		err := f.controller().ConnectWorkspace(context.Background(), connect42)
		if !errors.Is(err, entity.ErrSlackConnectFailed) || errors.Is(err, entity.ErrNotFound) {
			t.Errorf("%s: %v", name, err)
		}
		if len(f.slack.creates) != 0 || len(f.slack.ended) != 0 {
			t.Errorf("%s: made %v, ended %v", name, f.slack.creates, f.slack.ended)
		}
	}
}

// A claim that failed to be written posts nothing, whatever it says.
func TestAFailedClaimPostsNothing(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.fileErrs = map[string]error{"a": errors.New("redirected")}
	f.slack.infoErr = slacksvc.ErrNoFileAccess
	f.repo.EXPECT().ClaimSlackFilesNotice(gomock.Any(), int64(9)).Return(true, errors.New("commit"))
	replyOfFiles(t, f, SlackFile{ID: "F1", Name: "a.txt", URLPrivateDownload: "a"})
	if len(f.slack.replies) != 0 {
		t.Errorf("posted %v", f.slack.replies)
	}
}

// Asking about a refused file waits until the others are fetched.
func TestAskingWhyAFileFailedTakesNoOtherFilesTime(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.fileErrs = map[string]error{"a": errors.New("redirected")}
	before := -1
	f.slack.onInfo = func() { before = len(f.slack.downloads) }
	attachments, left, _ := f.controller().slackFiles(context.Background(), "xoxb-bot", []SlackFile{
		{ID: "F1", Name: "a.txt", URLPrivateDownload: "a"}, {ID: "F2", Name: "b.txt", URLPrivateDownload: "b"},
	})
	if len(attachments) != 1 || len(left) != 1 || before != 2 {
		t.Errorf("attached %d, left %v, asked after %d downloads", len(attachments), left, before)
	}
}

// Another app's bot added to the same team is checked as another team is.
func TestAddingAnotherBotThatCannotSeeTheChannelChangesNothing(t *testing.T) {
	f := newFlowFixture(t)
	f.spends()
	f.slack.checkErr = errors.New("slack: channel_not_found")
	link := teamLink(t, 42, "T1")
	link.BotUserID = "B0"
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
	err := f.controller().ConnectWorkspace(context.Background(), connect42)
	if !errors.Is(err, entity.ErrSlackConnectOtherBot) {
		t.Fatalf("err = %v", err)
	}
	if len(f.slack.creates) != 0 || len(f.slack.ended) != 0 || !slices.Equal(f.slack.checked, []string{"C1"}) {
		t.Errorf("creates %v, asked %v, ended %v", f.slack.creates, f.slack.checked, f.slack.ended)
	}
}

// The same bot added again is asked nothing.
func TestAddingTheSameBotAgainChecksNoChannel(t *testing.T) {
	f := newFlowFixture(t)
	f.spends()
	link := teamLink(t, 42, "T1")
	link.BotUserID = "B1"
	f.repo.EXPECT().SystemGetWorkspace(gomock.Any(), int64(42)).Return(model.Workspace{ID: 42, Name: "Demo"}, nil)
	f.repo.EXPECT().GetSlackWorkspaceLink(gomock.Any(), int64(42)).Return(link, nil)
	f.repo.EXPECT().ReplaceSlackWorkspaceLink(gomock.Any(), gomock.Any(), link).Return(true, nil)
	if err := f.controller().ConnectWorkspace(context.Background(), connect42); err != nil {
		t.Fatal(err)
	}
	if len(f.slack.checked) != 0 {
		t.Errorf("asked %v", f.slack.checked)
	}
}

func TestMentionLimitsFilesBeforeLookingThemUp(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"ok": "content"}
	files := make([]SlackFile, 10)
	for i := range files {
		files[i] = SlackFile{URLPrivateDownload: "ok"}
	}
	files = append(files, SlackFile{ID: "metadata"}, SlackFile{URLPrivateDownload: "extra"})
	got := replyOfFiles(t, f, files...)
	if len(got.Attachments) != 10 || len(f.slack.downloads) != 10 || len(f.slack.infoAsked) != 0 {
		t.Fatalf("attached %d, downloaded %v, asked %v", len(got.Attachments), f.slack.downloads, f.slack.infoAsked)
	}
	if got.Text != "see\n[Files not downloaded: only the first 10 files are considered]" {
		t.Error(got.Text)
	}
}

func TestMentionStopsAtFourMiBInTotal(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"first": strings.Repeat("x", 4<<20-1), "last": "y"}
	f.slack.infos = map[string]slacksvc.File{"next": {Name: "extra", URLPrivateDownload: "last", Permalink: "https://team.slack.com/files/extra", Size: 1}}
	// The third came with its id alone: it is still named and linked.
	got := replyOfFiles(t, f, SlackFile{URLPrivateDownload: "first"}, SlackFile{URLPrivateDownload: "last"}, SlackFile{ID: "next"},
		SlackFile{Name: "drive", IsExternal: true, URLPrivate: "https://drive.example/d"})
	if len(got.Attachments) != 2 || got.Attachments[0].Raw == nil || got.Attachments[1].Raw == nil || len(*got.Attachments[0].Raw) != 4<<20-1 || string(*got.Attachments[1].Raw) != "y" {
		t.Fatalf("expected two whole files, got %d", len(got.Attachments))
	}
	if !slices.Equal(f.slack.downloads, []string{"xoxb-bot first 4194304", "xoxb-bot last 1"}) || !slices.Equal(f.slack.infoAsked, []string{"xoxb-bot next"}) {
		t.Errorf("downloads %v, asked %v", f.slack.downloads, f.slack.infoAsked)
	}
	want := "see\n[File not downloaded: \"extra\" would exceed the 4 MiB limit for this message] https://team.slack.com/files/extra" +
		"\n[File not downloaded: \"drive\" is kept outside Slack] https://drive.example/d"
	if got.Text != want {
		t.Errorf("text %q, want %q", got.Text, want)
	}
}

// A file too big for what is left is not read, so the ordinary ones after it
// still arrive.
func TestAFileTooBigForTheMessageLeavesRoomForTheRest(t *testing.T) {
	f := newFlowFixture(t)
	f.slack.files = map[string]string{"shot": "png", "page": "log"}
	f.slack.infos = map[string]slacksvc.File{"shared": {Name: "shared.log", URLPrivateDownload: "shared", Size: 5 << 20}}
	// As Slack sends it, so that its name for the size is checked too.
	var big SlackFile
	if err := json.Unmarshal([]byte(`{"name":"big.log","url_private_download":"big","size":4194305}`), &big); err != nil {
		t.Fatal(err)
	}
	got := replyOfFiles(t, f, big,
		SlackFile{ID: "shared"},
		SlackFile{Name: "shot.png", URLPrivateDownload: "shot", Size: 3},
		SlackFile{Name: "page.log", URLPrivateDownload: "page", Size: 3},
	)
	if len(got.Attachments) != 2 || got.Attachments[0].Filename != "shot.png" || got.Attachments[1].Filename != "page.log" {
		t.Fatalf("attachments %+v", got.Attachments)
	}
	if !slices.Equal(f.slack.downloads, []string{"xoxb-bot shot 4194304", "xoxb-bot page 4194301"}) {
		t.Errorf("downloads %v", f.slack.downloads)
	}
	want := "see\n[File not downloaded: \"big.log\" would exceed the 4 MiB limit for this message]" +
		"\n[File not downloaded: \"shared.log\" would exceed the 4 MiB limit for this message]"
	if got.Text != want {
		t.Errorf("text %q, want %q", got.Text, want)
	}
}
