// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strconv"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/gofiber/fiber/v3"
	"github.com/mustafaturan/monoflake"
)

// FromClusterPingToHTTPResponse is the answer to an internal ping.
func FromClusterPingToHTTPResponse(instanceID, protocol string) []byte {
	b, _ := json.Marshal(view.ClusterPing{InstanceID: instanceID, Protocol: protocol})
	return b
}

// FromClusterReleaseToHTTPResponse is the answer to an account's release.
func FromClusterReleaseToHTTPResponse(account int64, acpLinks, mcpServers int) []byte {
	b, _ := json.Marshal(view.ClusterRelease{Account: strconv.FormatInt(account, 10), ACPLinks: acpLinks, MCPServers: mcpServers})
	return b
}

// FromClusterErrorToHTTPResponse is the body of an internal call's refusal.
func FromClusterErrorToHTTPResponse(code string) []byte {
	b, _ := json.Marshal(view.ClusterError{Error: code})
	return b
}

// FromClusterConnectionsToHTTPResponse answers GET /internal/v1/connections
// with byUser, the streams by base62 user id, keyed by the account's decimal
// id as protocol 1 writes every account key.
func FromClusterConnectionsToHTTPResponse(instanceID string, byUser map[string]int) []byte {
	out := view.ClusterConnections{Instance: instanceID, ByAccount: make(map[string]int, len(byUser))}
	for userID, n := range byUser {
		// A key that is no user id names no account: never send it as "0".
		if account := monoflake.IDFromBase62(userID).Int64(); account > 0 {
			out.ByAccount[strconv.FormatInt(account, 10)] += n
		}
	}
	b, _ := json.Marshal(out)
	return b
}

// FromClusterFanoutHTTPResponseToClusterConnectionsEntity reads
// the cluster proxy's fan-out answer, its decimal account keys back to base62 user
// ids. Nil if the answer cannot be read, lacks byAccount or instances, or
// names an account that is not a positive decimal id. Partial is set when it
// names a missing instance.
func FromClusterFanoutHTTPResponseToClusterConnectionsEntity(body []byte) *entity.ClusterConnections {
	var in view.ClusterFanoutConnections
	if err := json.Unmarshal(body, &in); err != nil || in.ByAccount == nil || in.Instances == nil {
		return nil
	}
	out := &entity.ClusterConnections{
		ByUser:    make(map[string]int, len(in.ByAccount)),
		Instances: in.Instances,
		Missing:   in.Missing,
		Partial:   len(in.Missing) > 0,
	}
	for key, n := range in.ByAccount {
		account, ok := parseClusterID(key)
		if !ok {
			return nil
		}
		out.ByUser[monoflake.ID(account).String()] += n
	}
	if out.Missing == nil {
		out.Missing = []string{}
	}
	return out
}

// parseClusterID reads an id as the protocol writes it: a positive int64 in
// decimal, with no sign.
func parseClusterID(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0 && s[0] != '+'
}

// FromClusterNoticeEntityToJSON is the notification sent for n.
func FromClusterNoticeEntityToJSON(n entity.ClusterNotice) []byte {
	body := view.ClusterNotice{ID: n.ID, Origin: n.Origin, Account: strconv.FormatInt(n.Account, 10), Kind: n.Kind}
	switch {
	case n.Row != 0:
		body.Row = strconv.FormatInt(n.Row, 10)
	case n.Kind == entity.ClusterNoticeFence:
		// A fence is its header alone.
	case n.Kind == entity.ClusterNoticeEvent:
		body.WorkspaceID = formatClusterID(n.WorkspaceID)
		body.Event = n.Event
	default:
		body.WorkspaceID = formatClusterID(n.CRUD.WorkspaceID)
		body.Action = int(n.CRUD.Action)
		body.ResourceType = int(n.CRUD.ResourceType)
		body.ResourceID = strconv.FormatInt(n.CRUD.ResourceID, 10)
	}
	b, _ := json.Marshal(body)
	return b
}

// formatClusterID writes an optional id: empty for none.
func formatClusterID(id int64) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(id, 10)
}

// FromJSONToClusterNoticeEntity reads a notification: its id, origin,
// account and kind, then either the row its body waits in, or the body
// itself, an event a JSON object, a CRUD event its codes and ids; a fence has
// none. Nil if any of it is missing or malformed.
func FromJSONToClusterNoticeEntity(b []byte) *entity.ClusterNotice {
	var body view.ClusterNotice
	if err := json.Unmarshal(b, &body); err != nil || body.ID == "" || body.Origin == "" {
		return nil
	}
	account, ok := parseClusterID(body.Account)
	if !ok || (body.Kind != entity.ClusterNoticeEvent && body.Kind != entity.ClusterNoticeCRUD && body.Kind != entity.ClusterNoticeFence) {
		return nil
	}
	n := &entity.ClusterNotice{ID: body.ID, Origin: body.Origin, Account: account, Kind: body.Kind}
	if body.Kind == entity.ClusterNoticeFence {
		return n
	}
	if body.Row != "" {
		if n.Row, ok = parseClusterID(body.Row); !ok {
			return nil
		}
		return n
	}
	var workspaceID int64
	if body.WorkspaceID != "" {
		if workspaceID, ok = parseClusterID(body.WorkspaceID); !ok {
			return nil
		}
	}
	if body.Kind == entity.ClusterNoticeEvent {
		// Compact, an event is one line: it is sent as one SSE data line.
		var event bytes.Buffer
		if json.Compact(&event, body.Event) != nil || event.Len() == 0 || event.Bytes()[0] != '{' {
			return nil
		}
		n.WorkspaceID, n.Event = workspaceID, event.Bytes()
		return n
	}
	resourceID, ok := parseClusterID(body.ResourceID)
	if !ok || body.Action <= 0 || body.ResourceType <= 0 {
		return nil
	}
	n.CRUD = entity.CRUDEvent{
		Action:       entity.Action(body.Action),
		WorkspaceID:  workspaceID,
		UserID:       account,
		ResourceType: entity.ResourceType(body.ResourceType),
		ResourceID:   resourceID,
	}
	return n
}

// FromHTTPRequestToClusterSlackAccountRequestEntity reads the request the
// cluster proxy asks the account of. Nil if the body is not JSON or Slack's
// body not standard base64; the handler checks the rest.
func FromHTTPRequestToClusterSlackAccountRequestEntity(c fiber.Ctx) *entity.ClusterSlackAccountRequest {
	var in view.ClusterSlackAccount
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return nil
	}
	body, err := base64.StdEncoding.DecodeString(in.Body)
	if err != nil {
		return nil
	}
	return &entity.ClusterSlackAccountRequest{Path: in.Path, ContentType: in.ContentType, Timestamp: in.Timestamp, Signature: in.Signature, Body: body}
}

// FromClusterSlackAccountToHTTPResponse answers it: account in decimal, or
// empty for none.
func FromClusterSlackAccountToHTTPResponse(account int64) []byte {
	out := view.ClusterSlackAccountAnswer{}
	if account > 0 {
		out.Account = strconv.FormatInt(account, 10)
	}
	b, _ := json.Marshal(out)
	return b
}
