// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package coremcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	mcpevent "github.com/agentrq/agentrq/backend/internal/controller/mcp"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
)

// actionsOfAnyone and actionsOfTheOwnPerson are every action of every tool of
// the account's server. A new one goes in one of them: in the second when the
// REST API refuses it to somebody working on another's account, or it leaves
// behind something that goes on once they have gone. It is then marked with
// ownAccountOnly, so that an agent in a shared account is refused it too.
var (
	actionsOfAnyone = []string{
		"events.create", "events.createTrigger", "events.delete", "events.deleteTrigger", "events.get", "events.getTrigger",
		"events.list", "events.listTasks", "events.listTriggers", "events.update", "events.updateTrigger",
		"machines.launchAgent", "machines.list", "machines.restartAgent", "machines.stopAgent",
		"memory.get", "memory.list",
		"pano.attach", "pano.comment", "pano.delete", "pano.edit", "pano.read", "pano.save",
		"skills.get", "skills.search",
		"task.create", "task.delete", "task.followUp", "task.get", "task.getAttachment", "task.list", "task.listAll",
		"task.messages", "task.changes", "task.reply", "task.respond", "task.updateAllowAll", "task.updateAssignee",
		"task.updateBody", "task.updateSchedule", "task.updateSortingOrder", "task.updateStatus",
		"workflows.create", "workflows.createStep", "workflows.delete", "workflows.deleteStep", "workflows.get",
		"workflows.getText", "workflows.list", "workflows.listSteps", "workflows.listTasks", "workflows.update",
		"workflows.replaceFromText",
		"workspace.create", "workspace.fork", "workspace.get", "workspace.list", "workspace.mergeFork",
		"workspace.stats", "workspace.update",
	}
	actionsOfTheOwnPerson = []string{
		"machines.createEnrolmentCode",
	}
)

func TestEveryActionSaysWhetherItIsTheOwnPersonsAlone(t *testing.T) {
	srv := NewServer(&taskCrud{}, "https://agentrq.example", nil)
	var asked []string
	listed := map[string]bool{}
	for _, tool := range srv.tools() {
		listed[tool.Name] = true
		for _, a := range tool.Actions {
			name := tool.Name + "." + a.Name
			own, anyone := slices.Contains(actionsOfTheOwnPerson, name), slices.Contains(actionsOfAnyone, name)
			if own == anyone {
				t.Errorf("%s: put it in one of actionsOfAnyone and actionsOfTheOwnPerson", name)
			}
			if own != a.OwnAccountOnly {
				t.Errorf("%s: OwnAccountOnly is %v", name, a.OwnAccountOnly)
			}
			asked = append(asked, name)
		}
	}
	for _, name := range slices.Concat(actionsOfAnyone, actionsOfTheOwnPerson) {
		if !slices.Contains(asked, name) {
			t.Errorf("%s is listed, and the server has no such action", name)
		}
	}

	// A tool that is not of actions would be seen by neither list.
	ctx := context.Background()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ss, err := srv.server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	res, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range res.Tools {
		if tool.Name != "help" && !listed[tool.Name] {
			t.Errorf("the tool %s is not of actions: say here who may call it", tool.Name)
		}
	}
}

func TestOwnPersonActionsAreRefusedInASharedAccount(t *testing.T) {
	srv := NewServer(&taskCrud{}, "https://agentrq.example", nil)
	srv.rights = auth.NewAgentRights(func(context.Context, int64) (bool, error) { return true, nil })
	res, _, _ := srv.handleMachinesTool(authedContext(), nil, MachinesToolParams{Action: "createEnrolmentCode"})
	if text := res.Content[0].(*mcp.TextContent).Text; !res.IsError || !strings.Contains(text, "machines.createEnrolmentCode: "+auth.ErrAgentNotOwner.Error()) {
		t.Errorf("answered %q", text)
	}
	if got := ownAccountOnly(mcpevent.ToolAction{Name: "x"}); !got.OwnAccountOnly {
		t.Error("not marked")
	}
}
