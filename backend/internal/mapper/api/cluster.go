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

// FromClusterDeliverRequestEntityToHTTPRequest is the body this instance
// sends to have an event delivered at the account's owner.
func FromClusterDeliverRequestEntityToHTTPRequest(rq entity.ClusterDeliverRequest) []byte {
	body := view.ClusterDeliver{Account: strconv.FormatInt(rq.Account, 10), Event: rq.Event}
	if rq.WorkspaceID != 0 {
		body.WorkspaceID = strconv.FormatInt(rq.WorkspaceID, 10)
	}
	b, _ := json.Marshal(body)
	return b
}

// FromHTTPRequestToClusterDeliverRequestEntity reads a delivered event's
// body: the account, the event a JSON object. Nil if any of it is missing or
// malformed. The handler checks the account against the signed one.
func FromHTTPRequestToClusterDeliverRequestEntity(c fiber.Ctx) *entity.ClusterDeliverRequest {
	var body view.ClusterDeliver
	if err := json.Unmarshal(c.Body(), &body); err != nil {
		return nil
	}
	account, ok := parseClusterID(body.Account)
	if !ok {
		return nil
	}
	var workspaceID int64
	if body.WorkspaceID != "" {
		if workspaceID, ok = parseClusterID(body.WorkspaceID); !ok {
			return nil
		}
	}
	// Compact, an event is one line: it is sent as one SSE data line.
	var event bytes.Buffer
	if json.Compact(&event, body.Event) != nil || event.Len() == 0 || event.Bytes()[0] != '{' {
		return nil
	}
	return &entity.ClusterDeliverRequest{Account: account, WorkspaceID: workspaceID, Event: event.Bytes()}
}

// parseClusterID reads an id as the protocol writes it: a positive int64 in
// decimal, with no sign.
func parseClusterID(s string) (int64, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n > 0 && s[0] != '+'
}

// FromClusterCRUDRequestEntityToHTTPRequest is the body this instance sends
// to have a CRUD event's in-memory consumers run at the account's owner.
func FromClusterCRUDRequestEntityToHTTPRequest(rq entity.ClusterCRUDRequest) []byte {
	ev := rq.Event
	body := view.ClusterCRUD{
		Account:      strconv.FormatInt(ev.UserID, 10),
		Origin:       rq.Origin,
		Action:       int(ev.Action),
		ResourceType: int(ev.ResourceType),
		ResourceID:   strconv.FormatInt(ev.ResourceID, 10),
	}
	if ev.WorkspaceID != 0 {
		body.WorkspaceID = strconv.FormatInt(ev.WorkspaceID, 10)
	}
	b, _ := json.Marshal(body)
	return b
}

// FromHTTPRequestToClusterCRUDRequestEntity reads a forwarded CRUD event's
// body: the account, the instance that made it, the resource and the
// action. Nil if any of it is missing or malformed. The handler checks the
// account against the signed one.
func FromHTTPRequestToClusterCRUDRequestEntity(c fiber.Ctx) *entity.ClusterCRUDRequest {
	var body view.ClusterCRUD
	if err := json.Unmarshal(c.Body(), &body); err != nil {
		return nil
	}
	account, ok := parseClusterID(body.Account)
	if !ok || body.Origin == "" || body.Action <= 0 || body.ResourceType <= 0 {
		return nil
	}
	resourceID, ok := parseClusterID(body.ResourceID)
	if !ok {
		return nil
	}
	var workspaceID int64
	if body.WorkspaceID != "" {
		if workspaceID, ok = parseClusterID(body.WorkspaceID); !ok {
			return nil
		}
	}
	return &entity.ClusterCRUDRequest{Origin: body.Origin, Event: entity.CRUDEvent{
		Action:       entity.Action(body.Action),
		WorkspaceID:  workspaceID,
		UserID:       account,
		ResourceType: entity.ResourceType(body.ResourceType),
		ResourceID:   resourceID,
	}}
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
