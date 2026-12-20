// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package teamapi

import "encoding/json"

// jsonNull is JSON's null.
var jsonNull = json.RawMessage("null")

// teamTaskFiles is task, a task's JSON as the server sends it, with the link
// of every file, its own and its messages', replaced by team teamID's route
// to it. That route checks the reader's session and the share on every read,
// so a teammate loses the file with the share; the public link would keep
// working. A list of files or messages that is empty or null is left out,
// as the server leaves it out. task itself is left as it is.
func teamTaskFiles(task map[string]json.RawMessage, teamID int64) (map[string]json.RawMessage, error) {
	out := make(map[string]json.RawMessage, len(task)+2)
	for k, v := range task {
		out[k] = v
	}
	base := "/api/v1/teams/" + id62(teamID) + "/tasks/" + idOf(task) + "/attachments/"
	if err := linkFiles(out, "attachments", base); err != nil {
		return nil, err
	}
	msgs, err := list(out["messages"])
	if err != nil {
		return nil, err
	}
	if msgs == nil {
		delete(out, "messages")
		return out, nil
	}
	for _, m := range msgs {
		if err := linkFiles(m, "attachments", base); err != nil {
			return nil, err
		}
	}
	out["messages"], err = json.Marshal(msgs)
	return out, err
}

// withoutFiles is task without its files and messages, for a task whose
// files cannot be read: a file's public link never reaches a team.
func withoutFiles(task map[string]json.RawMessage) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(task))
	for k, v := range task {
		out[k] = v
	}
	delete(out, "attachments")
	delete(out, "messages")
	return out
}

// teamPanoDoc is doc, a Pano doc's JSON as its owner's doc route sends it,
// as team teamID reads it: without its comments, linked tasks or the
// workspaces that wrote it, and with each file linked by the team's route
// to it and naming no workspace. The public link has no session, so it
// would outlive the share: a list of files that cannot be read is left out.
// doc itself is left as it is.
func teamPanoDoc(doc map[string]json.RawMessage, teamID int64) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(doc)+3)
	for k, v := range doc {
		out[k] = v
	}
	for _, k := range []string{"comments", "tasks", "createdByWorkspaceId", "updatedByWorkspaceId"} {
		delete(out, k)
	}
	base := "/api/v1/teams/" + id62(teamID) + "/pano/" + idOf(doc) + "/files/"
	for _, k := range []string{"files", "attachments"} {
		if linkFiles(out, k, base, "workspaceId") != nil {
			delete(out, k)
		}
	}
	return out
}

// linkFiles sets the url of each file listed at v's key to base and the
// file's id, and leaves out its keys named in drop; an empty or null list is
// left out.
func linkFiles(v map[string]json.RawMessage, key, base string, drop ...string) error {
	files, err := list(v[key])
	if err != nil {
		return err
	}
	if files == nil {
		delete(v, key)
		return nil
	}
	for _, f := range files {
		if f["url"], err = json.Marshal(base + idOf(f)); err != nil {
			return err
		}
		for _, k := range drop {
			delete(f, k)
		}
	}
	v[key], err = json.Marshal(files)
	return err
}

// list is raw, a list of objects' JSON; nil when it is absent, null or
// empty.
func list(raw json.RawMessage) ([]map[string]json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var out []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil || len(out) == 0 {
		return nil, err
	}
	for i, m := range out {
		if m == nil {
			out[i] = map[string]json.RawMessage{}
		}
	}
	return out, nil
}

// idOf is the id of v's JSON; "" when it has none or it is not a string,
// as the server reads it.
func idOf(v map[string]json.RawMessage) string {
	var id string
	_ = json.Unmarshal(v["id"], &id)
	return id
}

// setOrDrop sets v's key to s, or leaves it out when s is empty.
func setOrDrop(v map[string]json.RawMessage, key, s string) {
	if s == "" {
		delete(v, key)
		return
	}
	v[key], _ = json.Marshal(s)
}
