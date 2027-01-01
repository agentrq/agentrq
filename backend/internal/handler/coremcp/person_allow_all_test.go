// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/mustafaturan/monoflake"
)

const allowAllRefusal = "Allow all for this task is changed by the person, in AgentRQ."

// markedCrud refuses allow-all to a request marked as this server's, as the
// controller does for a supervisor workspace's task.
type markedCrud struct{ launchCrud }

func (c *markedCrud) UpdateTaskAllowAllCommands(ctx context.Context, req entity.UpdateTaskAllowAllCommandsRequest) (*entity.UpdateTaskAllowAllCommandsResponse, error) {
	if entity.ByAccountServer(ctx) {
		return nil, entity.ErrPersonSetsAllowAll
	}
	return &entity.UpdateTaskAllowAllCommandsResponse{Task: entity.Task{ID: req.TaskID}}, nil
}

// Every call here is marked as this server's, whichever token it carries, and
// the refusal reaches the agent as it is.
func TestSupervisorStreamable_MarksEveryCallAsItsOwn(t *testing.T) {
	const workspace = int64(1000)
	c := &markedCrud{launchCrud{supervisors: map[int64]bool{workspace: true}}}
	h := supervisorStreamHandler()
	h.crud, h.coremcpServer = c, NewServer(c, "https://agentrq.example", nil)
	for name, token := range map[string]string{
		"an account's token": signSupervisorToken(t, "access", time.Now().Add(time.Hour)),
		"a launch token":     mustMint(t)(supervisorTokens.CreateSupervisorLaunchToken("user-1", "", monoflake.ID(workspace).String(), 0)),
	} {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task","arguments":{"action":"updateAllowAll","payload":{"workspaceId":"0ZzhYQG2qtl","taskId":"0kGogHmaqvZ","allowAll":true}}}}`))
		req.Header = supervisorStreamRequest(token).Header
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
		w := httptest.NewRecorder()
		h.streamableHandler().ServeHTTP(w, req)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), allowAllRefusal) || !strings.Contains(w.Body.String(), `"isError":true`) {
			t.Errorf("%s: answered %d %s, want the refusal", name, w.Code, w.Body)
		}
	}
}

// Each action that takes allow-all says in its help what the refusal says.
func TestHelp_SaysAllowAllIsThePersons(t *testing.T) {
	s := &WorkspaceServer{}
	for tool, actions := range map[string][]string{"task": {"create", "updateAllowAll", "updateSchedule"}, "events": {"createTrigger", "updateTrigger"}, "workflows": {"createStep"}} {
		for _, action := range actions {
			res := toolResult(s.handleHelpTool(authedContext(), nil, HelpToolParams{Action: tool + "." + action}))
			if res.isError || !strings.Contains(res.text, allowAllRefusal) {
				t.Errorf("help %s.%s: %q", tool, action, res.text)
			}
		}
	}
	for _, action := range []string{"workspace.create", "workspace.update"} {
		if res := toolResult(s.handleHelpTool(authedContext(), nil, HelpToolParams{Action: action})); !strings.Contains(res.text, string(entity.ErrPersonNamesSupervisor)) {
			t.Errorf("help %s: %q", action, res.text)
		}
	}
}
