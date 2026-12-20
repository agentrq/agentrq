// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamlive

import (
	"encoding/json"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/addons/teams/teamrepo"
)

// teamOwner is the owner of a team's workspace, as a team page shows it.
type teamOwner struct {
	UserID  string `json:"userId"`
	Name    string `json:"name"`
	Picture string `json:"picture"`
}

// teamTask is task, a task's JSON as the server's own stream sends it, as
// team teamID sees it in workspace w: with its owner and the name it is
// shared under, and the link of every file, its own and its messages',
// replaced by the team's route to it. That route checks the reader's
// session and the share on every read, so a teammate loses the file with
// the share; the public link would keep working. task itself is left as it
// is: one event's task is sent to several teams. Every other field is the
// server's, as it sent it.
func teamTask(task map[string]json.RawMessage, w teamrepo.TeamWorkspaceRow, teamID int64) (map[string]json.RawMessage, error) {
	out := make(map[string]json.RawMessage, len(task)+2)
	for k, v := range task {
		out[k] = v
	}
	id, err := idOf(task)
	if err != nil {
		return nil, err
	}
	base := "/api/v1/teams/" + monoflake.ID(teamID).String() + "/tasks/" + id + "/attachments/"
	if raw, ok := task["attachments"]; ok {
		if out["attachments"], err = fileLinks(raw, base); err != nil {
			return nil, err
		}
	}
	if raw := task["messages"]; len(raw) > 0 && string(raw) != "null" {
		var msgs []map[string]json.RawMessage
		if err := json.Unmarshal(raw, &msgs); err != nil {
			return nil, err
		}
		for _, m := range msgs {
			if raw, ok := m["attachments"]; ok {
				if m["attachments"], err = fileLinks(raw, base); err != nil {
					return nil, err
				}
			}
		}
		if out["messages"], err = json.Marshal(msgs); err != nil {
			return nil, err
		}
	}
	if out["owner"], err = json.Marshal(teamOwner{UserID: monoflake.ID(w.UserID).String(), Name: w.OwnerName, Picture: w.OwnerPicture}); err != nil {
		return nil, err
	}
	out["sharedName"], err = json.Marshal(w.SharedName)
	return out, err
}

// fileLinks is raw, a list of files' JSON, each with its url the team's
// route to it, base and its id; an empty list or null, as it was.
func fileLinks(raw json.RawMessage, base string) (json.RawMessage, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return raw, nil
	}
	var files []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &files); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return raw, nil
	}
	for _, f := range files {
		id, err := idOf(f)
		if err != nil {
			return nil, err
		}
		url, err := json.Marshal(base + id)
		if err != nil {
			return nil, err
		}
		f["url"] = url
	}
	return json.Marshal(files)
}

// idOf is the id of v's JSON, "" when it has none.
func idOf(v map[string]json.RawMessage) (string, error) {
	var id string
	if raw, ok := v["id"]; ok {
		if err := json.Unmarshal(raw, &id); err != nil {
			return "", err
		}
	}
	return id, nil
}
