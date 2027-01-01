// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package slack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	slackapi "github.com/slack-go/slack"
)

// fileHost is where Slack keeps files, by its documentation: the only host a
// workspace's token is sent to for one.
const fileHost = "files.slack.com"

const (
	// fileTimeout bounds one file, its redirects and its body together.
	fileTimeout   = 30 * time.Second
	fileRedirects = 5
)

const (
	// ErrNotFileHost is an address that is not https on Slack's file host.
	ErrNotFileHost err = "slack: not a file address of Slack's"
	// ErrFileTooLarge is a file over the size asked for.
	ErrFileTooLarge err = "slack: the file is too large"
	// ErrNoFileAccess is a token that may not read files, as of a workspace
	// connected without files:read.
	ErrNoFileAccess err = "slack: the token may not read files"

	errRedirects err = "slack: too many redirects"
	// errRedirectedAway is Slack not serving the file, as to a token that may
	// not read files: it sends the request to a sign-in page, which is not
	// followed.
	errRedirectedAway err = "slack: the file was redirected off the file host"
	// errRequest stands for any other failed request, whose own words may
	// name an address.
	errRequest err = "slack: the request failed"
)

// File is what Slack says of a file it keeps.
type File struct {
	Name, MimeType                            string
	URLPrivateDownload, URLPrivate, Permalink string
	// Mode and IsExternal say a file is kept outside Slack.
	Mode       string
	IsExternal bool
	Size       int64
}

// FileInfo asks Slack about a file. A token that may not read files is
// ErrNoFileAccess.
func (s *service) FileInfo(ctx context.Context, token, fileID string) (File, error) {
	if !s.IsEnabled() {
		return File{}, errDisabled
	}
	f, _, _, err := slackapi.New(token).GetFileInfoContext(ctx, fileID, 1, 1)
	// Slack's own refusals name no address, and say why in the log.
	var refused slackapi.SlackErrorResponse
	var limited *slackapi.RateLimitedError
	switch {
	case IsMissingScope(err):
		return File{}, ErrNoFileAccess
	case errors.As(err, &refused), errors.As(err, &limited):
		return File{}, fmt.Errorf("slack: ask about a file: %w", err)
	case err != nil:
		return File{}, fmt.Errorf("slack: ask about a file: %w", cause(err))
	}
	return File{Name: f.Name, MimeType: f.Mimetype, URLPrivateDownload: f.URLPrivateDownload,
		URLPrivate: f.URLPrivate, Permalink: f.Permalink, Mode: f.Mode, IsExternal: f.IsExternal, Size: int64(f.Size)}, nil
}

func isFileURL(u *url.URL) bool { return u.Scheme == "https" && u.Host == fileHost }

// fileAddress is where u's file is asked for. The scheme and host are written
// here, never copied from u, which gives only its path and query: nothing from
// outside chooses where the token goes.
func fileAddress(u *url.URL) string {
	address := "https://" + fileHost + "/" + strings.TrimLeft(u.EscapedPath(), "/")
	if u.RawQuery != "" {
		address += "?" + u.RawQuery
	}
	return address
}

// FileBudget counts bytes read across a message's sequential downloads,
// including partial bodies that fail or turn out to be too large.
type FileBudget struct {
	Remaining int64
}

func (s *service) DownloadFile(ctx context.Context, token, fileURL string, budget *FileBudget) ([]byte, error) {
	if !s.IsEnabled() {
		return nil, errDisabled
	}
	ctx, cancel := context.WithTimeout(ctx, fileTimeout)
	defer cancel()
	var req *http.Request
	from, err := url.Parse(fileURL)
	if err == nil && isFileURL(from) {
		req, err = http.NewRequestWithContext(ctx, http.MethodGet, fileAddress(from), nil)
	}
	if err != nil || req == nil {
		return nil, ErrNotFileHost
	}
	req.Header.Set("Authorization", "Bearer "+token)

	client := &http.Client{
		Transport: s.files,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) > fileRedirects {
				return errRedirects
			}
			if !isFileURL(next.URL) {
				return errRedirectedAway
			}
			to, err := url.Parse(fileAddress(next.URL))
			next.URL, next.Host = to, ""
			return err
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("slack: download a file: %w", cause(err))
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("slack: download a file: status %d", resp.StatusCode)
	}
	maxBytes := budget.Remaining
	if resp.ContentLength > maxBytes {
		return nil, ErrFileTooLarge
	}
	// One byte over, to tell a file of the limit from a longer one.
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	budget.Remaining = max(0, maxBytes-int64(len(b)))
	if err != nil {
		return nil, fmt.Errorf("slack: download a file: %w", err)
	}
	if int64(len(b)) > maxBytes {
		return nil, ErrFileTooLarge
	}
	return b, nil
}

// cause is what of a failed request may be logged. The address names the file,
// and Go quotes a redirect's Location whole when it cannot parse it: only the
// errors known to name neither are passed on.
func cause(failed error) error {
	for _, known := range []error{errRedirects, errRedirectedAway, context.DeadlineExceeded, context.Canceled} {
		if errors.Is(failed, known) {
			return known
		}
	}
	var conn *net.OpError
	if errors.As(failed, &conn) {
		return conn
	}
	return errRequest
}
