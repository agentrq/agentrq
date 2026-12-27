// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon/apitest"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/mustafaturan/monoflake"
)

// Every way in that takes a schedule answers one it cannot read with a
// sentence, and stores nothing: a 400 in the API, a refusal in both MCP
// servers. A time zone with no fields after it used to end the connection.
func TestAScheduleWithoutFieldsIsRefusedEverywhere(t *testing.T) {
	const noFields = "invalid cron schedule: a time zone must be followed by 5 fields (minute hour dom month dow)"
	const notFive = "cron schedule must have exactly 5 fields (minute hour dom month dow)"
	specs := []string{"TZ=", "CRON_TZ=", "TZ=Europe/Berlin", "nonsense"}

	appOnSQLiteAndPostgres(t, func(t *testing.T, a *App, signIn func(*http.Request)) {
		c := apitest.New(t, a.server.(http.Handler), signIn, "../../openapi.yaml")
		f := madeFormThings(t, a, c)
		db := a.db.Conn(t.Context())
		workspace := monoflake.IDFromBase62(f.workspace).Int64()
		const taskID, brokenID, triggerID = 880001, 880002, 880003
		now := time.Now()
		for _, row := range []any{
			&model.Task{ID: taskID, UserID: contractUser, WorkspaceID: workspace, Title: "t", CreatedBy: "human", Assignee: "human", Status: "cron", CronSchedule: "0 9 * * *", CreatedAt: now, UpdatedAt: now},
			&model.Task{ID: brokenID, UserID: contractUser, WorkspaceID: workspace, Title: "broken", CreatedBy: "human", Assignee: "human", Status: "cron", CronSchedule: "TZ=", CreatedAt: now, UpdatedAt: now},
			&model.EventTrigger{ID: triggerID, UserID: contractUser, EventID: monoflake.IDFromBase62(f.start).Int64(), WorkspaceID: workspace, Title: "t", CronSchedule: "0 9 * * *"},
		} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}
		task, trigger := monoflake.ID(taskID).String(), monoflake.ID(triggerID).String()
		tasks, triggers := "/workspaces/"+f.workspace+"/tasks", "/events/"+f.start+"/triggers"

		tokens := auth.NewTokenService(auth.TokenConfig{APISecret: "acp-test-secret", MCPSecret: "acp-test-secret"})
		coreToken, err := tokens.CreateSupervisorToken(monoflake.ID(contractUser).String(), "coremcp", "access")
		if err != nil {
			t.Fatal(err)
		}
		// The supervisor's server keeps no session, so there is none to open.
		core := &pinAgent{t: t, handler: a.server.(http.Handler), path: "/mcp", token: coreToken}
		agent := connectPinAgent(t, a, contractUser, workspace, "claude-code")

		message := func(body []byte) string {
			var got struct {
				Error struct{ Message string }
			}
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatalf("answered %s", body)
			}
			return got.Error.Message
		}
		// An account makes one task a second, refused ones too.
		waitToCreate := func(creates bool) {
			if creates {
				time.Sleep(1100 * time.Millisecond)
			}
		}
		for _, spec := range specs {
			for _, door := range []struct {
				name, method, path string
				body               map[string]any
				want               string
			}{
				{"a new task", http.MethodPost, tasks, map[string]any{"task": map[string]any{"title": "t", "createdBy": "human", "assignee": "human", "cronSchedule": spec}}, noFields},
				{"a new task that is not to run yet", http.MethodPost, tasks, map[string]any{"task": map[string]any{"title": "t", "createdBy": "human", "assignee": "human", "status": "notstarted", "cronSchedule": spec}}, noFields},
				{"a task's schedule", http.MethodPut, tasks + "/" + task + "/scheduled", map[string]any{"task": map[string]any{"title": "t", "createdBy": "human", "assignee": "human", "cronSchedule": spec}}, noFields},
				{"a new trigger", http.MethodPost, triggers, map[string]any{"workspaceId": f.workspace, "title": "t", "cronSchedule": spec}, notFive},
				{"a trigger's schedule", http.MethodPatch, triggers + "/" + trigger, map[string]any{"keepOmitted": true, "cronSchedule": spec}, notFive},
			} {
				want := door.want
				if spec == "nonsense" && want == noFields {
					want = "invalid cron schedule: expected exactly 5 fields, found 1: [nonsense]"
				}
				waitToCreate(door.path == tasks)
				if got := message(c.Expect(http.StatusBadRequest, door.method, door.path, door.body)); got != want {
					t.Errorf("%s, %q: said %q, want %q", door.name, spec, got, want)
				}
			}

			for _, door := range []struct {
				agent        *pinAgent
				tool, action string
				payload      map[string]any
			}{
				{agent, "task", "create", map[string]any{"title": "t", "body": "b", "cronSchedule": spec}},
				{core, "task", "create", map[string]any{"workspaceId": f.workspace, "title": "t", "body": "b", "cronSchedule": spec}},
				{core, "task", "updateSchedule", map[string]any{"workspaceId": f.workspace, "taskId": task, "cronSchedule": spec}},
				{core, "events", "createTrigger", map[string]any{"eventId": f.start, "workspaceId": f.workspace, "title": "t", "body": "b", "cronSchedule": spec}},
				{core, "events", "updateTrigger", map[string]any{"triggerId": trigger, "workspaceId": f.workspace, "title": "t", "body": "b", "cronSchedule": spec}},
			} {
				waitToCreate(door.agent == core && door.action == "create")
				if text, refused := door.agent.tool(door.tool, door.action, door.payload); !refused || !strings.Contains(text, notFive) {
					t.Errorf("%s %s %s, %q: answered %q (refused: %v), want %q", door.agent.path, door.tool, door.action, spec, text, refused, notFive)
				}
			}
		}
		waitToCreate(true)
		if got := message(c.Expect(http.StatusBadRequest, http.MethodPost, tasks, map[string]any{"task": map[string]any{"title": "t", "createdBy": "human", "assignee": "human", "status": "cron"}})); got != "cronSchedule is required for a scheduled task" {
			t.Errorf("a scheduled task with no schedule: said %q", got)
		}

		var stored, changed int64
		db.Model(&model.Task{}).Where("workspace_id = ?", workspace).Count(&stored)
		db.Model(&model.Task{}).Where("id = ? AND cron_schedule <> ?", taskID, "0 9 * * *").Count(&changed)
		if stored != 2 || changed != 0 {
			t.Errorf("%d tasks and %d changed schedules, want the 2 seeded and none", stored, changed)
		}
		db.Model(&model.EventTrigger{}).Where("workspace_id = ? AND cron_schedule = ?", workspace, "0 9 * * *").Count(&stored)
		if stored != 1 {
			t.Errorf("%d triggers on the seeded schedule, want 1", stored)
		}

		// One stored before can be read, renamed and given a schedule.
		broken := tasks + "/" + monoflake.ID(brokenID).String()
		c.Expect(http.StatusOK, http.MethodGet, broken, nil)
		c.Expect(http.StatusOK, http.MethodPut, broken+"/scheduled", map[string]any{"keepOmitted": true, "task": map[string]any{"title": "renamed"}})
		c.Expect(http.StatusOK, http.MethodPut, broken+"/scheduled", map[string]any{"keepOmitted": true, "task": map[string]any{"cronSchedule": "TZ=Europe/Berlin 0 9 * * *"}})
	})
}
