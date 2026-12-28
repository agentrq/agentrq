// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
)

// workspaceActionsOfAnyone and workspaceActionsOfTheOwnPerson are every action
// of every tool of a workspace's server. A new one goes in one of them: in the
// second when it reaches what somebody working on another's account may not,
// or acts as the account's own person. It is then marked OwnAccountOnly, so
// that an agent in a shared account is refused it.
var (
	workspaceActionsOfAnyone = []string{
		"memory.delete", "memory.load", "memory.save",
		"pano.attach", "pano.comment", "pano.delete", "pano.edit", "pano.read", "pano.save",
		"siteTools.getDefinition", "siteTools.search",
		"skills.delete", "skills.load", "skills.save", "skills.search",
		"task.create", "task.elicit", "task.get", "task.getAttachment", "task.reply", "task.updateBody", "task.updateStatus",
		"workspace.get", "workspace.publishEvent",
	}
	workspaceActionsOfTheOwnPerson = []string{"siteTools.call"}
)

func TestEveryWorkspaceActionSaysWhetherItIsTheOwnPersonsAlone(t *testing.T) {
	ps := &WorkspaceServer{}
	var listed []string
	for _, tool := range ps.tools() {
		for _, a := range tool.Actions {
			name := tool.Name + "." + a.Name
			listed = append(listed, name)
			own, anyone := slices.Contains(workspaceActionsOfTheOwnPerson, name), slices.Contains(workspaceActionsOfAnyone, name)
			if own == anyone {
				t.Errorf("%s: put it in one of workspaceActionsOfAnyone and workspaceActionsOfTheOwnPerson", name)
			}
			if own != a.OwnAccountOnly {
				t.Errorf("%s: OwnAccountOnly is %v", name, a.OwnAccountOnly)
			}
			if !own {
				continue
			}
			res, _, err := RunAction(context.Background(), nil, func(context.Context) error { return auth.ErrAgentNotOwner }, tool.Name, tool.Actions, a.Name, nil)
			if err != nil || !res.IsError || !strings.Contains(toolText(res), auth.ErrAgentNotOwner.Error()) {
				t.Errorf("%s in a shared account: %s, %v", name, toolText(res), err)
			}
		}
	}
	for _, name := range slices.Concat(workspaceActionsOfAnyone, workspaceActionsOfTheOwnPerson) {
		if !slices.Contains(listed, name) {
			t.Errorf("%s is listed and no tool has it", name)
		}
	}
}
