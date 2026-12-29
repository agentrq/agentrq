// Copyright 2026 Contextual, Inc. https://agentrq.com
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
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	slackapi "github.com/slack-go/slack"
)

// filesFrom is a service whose every request answer answers, whatever host it
// names, and the addresses asked with the token each carried.
func filesFrom(answer http.HandlerFunc) (*service, *[]string) {
	var asked []string
	s := &service{cfg: Config{Enabled: true, ClientID: "i", ClientSecret: "s"}}
	s.files = roundTripper(func(r *http.Request) (*http.Response, error) {
		asked = append(asked, r.URL.String()+" "+r.Header.Get("Authorization"))
		w := httptest.NewRecorder()
		answer(w, r)
		res := w.Result()
		res.Request = r
		return res, nil
	})
	return s, &asked
}

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

const fileAt = "https://files.slack.com/files-pri/T1-F1/download/a.txt"

func TestDownloadFileTakesSlacksFile(t *testing.T) {
	s, asked := filesFrom(func(w http.ResponseWriter, r *http.Request) {
		if _, limited := r.Context().Deadline(); !limited {
			t.Error("the request has no time limit")
		}
		_, _ = w.Write([]byte("12345"))
	})
	b, err := s.DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 5})
	if err != nil || string(b) != "12345" {
		t.Fatalf("%q, %v", b, err)
	}
	if len(*asked) != 1 || (*asked)[0] != fileAt+" Bearer tok" {
		t.Errorf("asked %q", *asked)
	}
}

// Only https on the file host itself, compared as a host: nothing is asked of
// any other, so no other hears the token.
func TestDownloadFileAsksOnlyTheFileHost(t *testing.T) {
	for _, address := range []string{
		"http://files.slack.com/a",
		"https://example.com/a",
		"https://slack.com/a",
		"https://hooks.slack.com/a",
		"https://files.slack.com.example.com/a",
		"https://example.com/files.slack.com/a",
		"https://files.slack.com@example.com/a",
		"https://files.slack.com:8443/a",
		"https://FILES.SLACK.COM.example.com/a",
		"https://files.\u017flack.com/a",
		"files.slack.com/a",
		"://nope",
		"",
	} {
		s, asked := filesFrom(func(http.ResponseWriter, *http.Request) {})
		if _, err := s.DownloadFile(context.Background(), "tok", address, &FileBudget{Remaining: 10}); !errors.Is(err, ErrNotFileHost) {
			t.Errorf("%q: %v", address, err)
		}
		if len(*asked) != 0 {
			t.Errorf("%q: asked %q", address, *asked)
		}
	}
}

// The scheme and host of a request are the server's own: an address gives only
// its path and query, the first and after a redirect.
func TestDownloadFileTakesOnlyPathAndQueryFromAnAddress(t *testing.T) {
	to := "https://user:pass@files.slack.com//example.com/b%2Fc?t=2#part"
	s, asked := filesFrom(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery == "t=1" {
			w.Header().Set("Location", to)
			w.WriteHeader(http.StatusFound)
		}
	})
	address := "https://user:pass@files.slack.com/a%2Fb%20c?t=1#part"
	if _, err := s.DownloadFile(context.Background(), "tok", address, &FileBudget{Remaining: 5}); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"https://files.slack.com/a%2Fb%20c?t=1 Bearer tok",
		"https://files.slack.com/example.com/b%2Fc?t=2 Bearer tok",
	}
	if !slices.Equal(*asked, want) {
		t.Errorf("asked %q, want %q", *asked, want)
	}
}

func TestDownloadFileChecksEveryRedirect(t *testing.T) {
	for name, tc := range map[string]struct {
		to    []string
		want  error
		asked int
	}{
		"on the file host": {[]string{"/other"}, nil, 2},
		"to another host":  {[]string{"https://example.com/a?key=secret"}, errRedirectedAway, 1},
		"to plain http":    {[]string{"http://files.slack.com/a"}, errRedirectedAway, 1},
		"a later one":      {[]string{"/other", "https://example.com/a"}, errRedirectedAway, 2},
		"without end":      {[]string{"/1", "/2", "/3", "/4", "/5", "/6", "/7"}, errRedirects, fileRedirects + 1},
	} {
		t.Run(name, func(t *testing.T) {
			hops := tc.to
			s, asked := filesFrom(func(w http.ResponseWriter, r *http.Request) {
				if len(hops) == 0 {
					_, _ = w.Write([]byte("ok"))
					return
				}
				w.Header().Set("Location", hops[0])
				hops = hops[1:]
				w.WriteHeader(http.StatusFound)
			})
			_, err := s.DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 10})
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if err != nil && strings.Contains(err.Error(), "secret") {
				t.Errorf("the error carries the address: %v", err)
			}
			if len(*asked) != tc.asked {
				t.Errorf("asked %q, want %d", *asked, tc.asked)
			}
			for _, a := range *asked {
				if !strings.HasPrefix(a, "https://files.slack.com/") {
					t.Errorf("asked %q", a)
				}
			}
		})
	}
}

func TestDownloadFileTakesNoMoreThanAsked(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"the length says so": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", "6")
			_, _ = w.Write([]byte("123456"))
		},
		"no length is given": func(w http.ResponseWriter, _ *http.Request) {
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte("123456"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(answer)
			defer srv.Close()
			s, _ := filesFrom(nil)
			s.files = roundTripper(func(r *http.Request) (*http.Response, error) {
				to, err := http.NewRequestWithContext(r.Context(), r.Method, srv.URL, nil)
				if err != nil {
					return nil, err
				}
				return http.DefaultTransport.RoundTrip(to)
			})
			if _, err := s.DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 5}); !errors.Is(err, ErrFileTooLarge) {
				t.Errorf("err = %v", err)
			}
		})
	}
}

type cutShort struct{}

func (cutShort) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestDownloadFileFailures(t *testing.T) {
	s, _ := filesFrom(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	if _, err := s.DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 5}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Errorf("refused: %v", err)
	}
	s.files = roundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, ContentLength: -1, Body: io.NopCloser(cutShort{})}, nil
	})
	if _, err := s.DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 5}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("cut short: %v", err)
	}
	s.files = roundTripper(func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancel()
	if _, err := s.DownloadFile(ctx, "tok", fileAt, &FileBudget{Remaining: 5}); !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "a.txt") {
		t.Errorf("out of time: %v", err)
	}
	if _, err := New(Config{}).DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 5}); !errors.Is(err, errDisabled) {
		t.Errorf("disabled: %v", err)
	}
}

// What reaches the log names no address: not the file's, and not a redirect's
// Location, which Go quotes whole when it cannot parse it.
func TestDownloadFileErrorsNameNoAddress(t *testing.T) {
	s, _ := filesFrom(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "%zz-secret")
		w.WriteHeader(http.StatusFound)
	})
	_, err := s.DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 5})
	if !errors.Is(err, errRequest) || strings.Contains(err.Error(), "secret") {
		t.Errorf("a Location that does not parse: %v", err)
	}
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	s.files = roundTripper(func(*http.Request) (*http.Response, error) { return nil, refused })
	if _, err := s.DownloadFile(context.Background(), "tok", fileAt, &FileBudget{Remaining: 5}); !errors.Is(err, refused) || strings.Contains(err.Error(), "a.txt") {
		t.Errorf("no connection: %v", err)
	}
}

func TestIsRefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"Slack says no":   {slackapi.SlackErrorResponse{Err: "not_in_channel"}, true},
		"too many":        {&slackapi.RateLimitedError{}, true},
		"broken part way": {slackapi.SlackErrorResponse{Err: "fatal_error"}, false},
		"no answer":       {context.DeadlineExceeded, false},
		"a server error":  {slackapi.StatusCodeError{Code: 502}, false},
		"none":            {nil, false},
	} {
		if err := tc.err; err != nil {
			tc.err = fmt.Errorf("slack: post: %w", err)
		}
		if got := IsRefusal(tc.err); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestFileBudgetIncludesFailedReads(t *testing.T) {
	s, _ := filesFrom(nil)
	budget := &FileBudget{Remaining: 5}
	s.files = roundTripper(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: -1, Body: io.NopCloser(io.MultiReader(strings.NewReader("abc"), cutShort{}))}, nil
	})
	if data, err := s.DownloadFile(t.Context(), "tok", fileAt, budget); !errors.Is(err, io.ErrUnexpectedEOF) || data != nil || budget.Remaining != 2 {
		t.Fatalf("partial read returned %q, %v, %d bytes left", data, err, budget.Remaining)
	}
	s, _ = filesFrom(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "3")
		_, _ = w.Write([]byte("abc"))
	})
	if data, err := s.DownloadFile(t.Context(), "tok", fileAt, budget); !errors.Is(err, ErrFileTooLarge) || data != nil || budget.Remaining != 2 {
		t.Fatalf("known length returned %q, %v, %d bytes left", data, err, budget.Remaining)
	}
	s, _ = filesFrom(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("abc")) })
	if data, err := s.DownloadFile(t.Context(), "tok", fileAt, budget); !errors.Is(err, ErrFileTooLarge) || data != nil || budget.Remaining != 0 {
		t.Fatalf("unknown length returned %q, %v, %d bytes left", data, err, budget.Remaining)
	}
}
