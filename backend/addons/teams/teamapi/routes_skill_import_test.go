// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/addons/teams/teamskill"
	"github.com/agentrq/agentrq/backend/internal/controller/crud"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

// progressTeamSkills tells an import's progress done by done up to total,
// then answers with err, or as teamSkillCrud does.
type progressTeamSkills struct {
	teamskill.Controller
	total int
	err   error
}

func (p progressTeamSkills) ImportTeamSkills(ctx context.Context, rq entity.ImportTeamSkillsRequest) (*entity.ImportTeamSkillsResponse, error) {
	if rq.Progress != nil {
		for done := 0; done <= p.total; done++ {
			rq.Progress(done, p.total)
		}
	}
	rq.Progress = nil
	return (&teamSkillCrud{err: p.err}).ImportTeamSkills(ctx, rq)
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

func teamSkillApp(c teamskill.Controller) *fiber.App {
	app := fiber.New()
	app.Use(func(ctx fiber.Ctx) error {
		ctx.Locals("user_id", tsUser)
		return ctx.Next()
	})
	Routes(withHost(Params{Skills: c}))(app)
	return app
}

func TestImportTeamSkills_StreamsItsProgress(t *testing.T) {
	path := "/teams/" + monoflake.ID(1).String() + "/team-workspaces/" + monoflake.ID(50).String() + "/skills/import"
	ct, got := streamed(t, teamSkillApp(progressTeamSkills{total: 1}), path, `{"url":"https://github.com/o/r"}`)
	if ct != "text/event-stream" {
		t.Errorf("content type %q", ct)
	}
	if !strings.HasPrefix(got, "event: progress\ndata: {\"done\":0,\"total\":1}\n\nevent: progress\ndata: {\"done\":1,\"total\":1}\n\nevent: result\ndata: {\"status\":200,\"body\":{\"imported\":") {
		t.Errorf("stream: %s", got)
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		// A skill refusal of the server's reaches the add-on as the
		// server's skill routes would answer it.
		{crud.AddOnSkillError(&crud.SkillError{Kind: crud.SkillUpstream, Message: "GitHub is down"}), `"status":502`},
		{&entity.TeamVersionError{}, `"status":409`},
		{errors.New("boom"), `"status":500`},
	} {
		_, got := streamed(t, teamSkillApp(progressTeamSkills{err: c.err}), path, `{"url":"u"}`)
		if !strings.Contains(got, "event: result\ndata: {"+c.want+",\"body\":{") {
			t.Errorf("%v streams %s, want %s", c.err, got, c.want)
		}
	}

	// Without asking for the stream, the answer is JSON as before.
	code, body := doTeamSkill(t, progressTeamSkills{total: 2}, http.MethodPost, path, `{"url":"u"}`)
	if code != http.StatusOK || !strings.HasPrefix(body, `{"imported":`) {
		t.Errorf("a plain import answered %d %s", code, body)
	}
}

// Between the first and the last, progress is written at most once an
// interval.
func TestStreamImport_WritesProgressOnceAnInterval(t *testing.T) {
	var out bytes.Buffer
	w := bufio.NewWriter(&out)
	streamImport(context.Background(), w, func(_ context.Context, progress teamentity.ImportProgress) ([]byte, int) {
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
