// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/gofiber/fiber/v3"
)

// progressCrud tells an import's progress done by done up to total, then
// answers with err, or as skillCrud does.
type progressCrud struct {
	crud.Controller
	total int
	err   error
}

func (p *progressCrud) tell(progress entity.ImportProgress) {
	if progress == nil {
		// Answered as JSON: nobody to tell.
		return
	}
	for done := 0; done <= p.total; done++ {
		progress(done, p.total)
	}
}

func (p *progressCrud) ImportSkills(ctx context.Context, rq entity.ImportSkillsRequest) (*entity.ImportSkillsResponse, error) {
	p.tell(rq.Progress)
	rq.Progress = nil
	return (&skillCrud{err: p.err}).ImportSkills(ctx, rq)
}

// streamed posts an import asking for its progress, and returns the content
// type and the stream.
func streamed(t *testing.T, app *fiber.App, path, body string) (string, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	res, err := app.Test(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("a stream is answered 200 whatever the import's own status, got %d", res.StatusCode)
	}
	return res.Header.Get("Content-Type"), string(b)
}

func TestImportSkills_StreamsItsProgress(t *testing.T) {
	ct, got := streamed(t, skillApp(&progressCrud{total: 3}), "/skills/import", `{"url":"https://github.com/o/r"}`)
	if ct != "text/event-stream" {
		t.Errorf("content type %q", ct)
	}
	// The first and the last are always written; those between come at most
	// once an interval, so none here.
	want := "event: progress\ndata: {\"done\":0,\"total\":3}\n\n" +
		"event: progress\ndata: {\"done\":3,\"total\":3}\n\n" +
		"event: result\ndata: {\"status\":200,\"body\":{\"imported\":[{"
	if !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "}}\n\n") || strings.Count(got, "\n") != 9 {
		t.Errorf("stream:\n%s\nwant it to start\n%s", got, want)
	}

	_, got = streamed(t, skillApp(&progressCrud{err: &crud.SkillError{Kind: crud.SkillInvalid, Message: "not a repository"}}), "/skills/import", `{"url":"u"}`)
	if !strings.Contains(got, "event: result\ndata: {\"status\":422,\"body\":{\"error\":{") || !strings.Contains(got, "not a repository") {
		t.Errorf("a refusal streams as its status and body: %s", got)
	}
}

// Between the first and the last, progress is written at most once an
// interval.
func TestStreamImport_WritesProgressOnceAnInterval(t *testing.T) {
	var out bytes.Buffer
	w := bufio.NewWriter(&out)
	streamImport(context.Background(), w, func(_ context.Context, progress entity.ImportProgress) ([]byte, int) {
		progress(0, 4)
		progress(1, 4)
		time.Sleep(20 * time.Millisecond)
		progress(2, 4)
		progress(3, 4)
		progress(4, 4)
		return []byte(`{}`), http.StatusCreated
	}, 10*time.Millisecond)
	var done []string
	for _, line := range strings.Split(out.String(), "\n") {
		if d, ok := strings.CutPrefix(line, "data: {\"done\":"); ok {
			done = append(done, d[:1])
		}
	}
	if strings.Join(done, ",") != "0,2,4" || !strings.HasSuffix(out.String(), "event: result\ndata: {\"status\":201,\"body\":{}}\n\n") {
		t.Errorf("stream:\n%s", out.String())
	}
}
