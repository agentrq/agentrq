// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
	"github.com/gofiber/fiber/v3"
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

// FromClusterMembersToHTTPResponse answers GET /internal/v1/members.
func FromClusterMembersToHTTPResponse(m entity.ClusterMembers) []byte {
	out := view.ClusterMembers{Now: clusterTime(m.Now), Current: fromClusterMemberList(m.Current), Next: fromClusterMemberList(m.Next)}
	for _, f := range m.FormerAccounts {
		out.FormerAccounts = append(out.FormerAccounts, view.ClusterFormerAccount{Former: strconv.FormatInt(f.Former, 10), Account: strconv.FormatInt(f.Account, 10)})
	}
	b, _ := json.Marshal(out)
	return b
}

func fromClusterMemberList(l *entity.ClusterMemberList) *view.ClusterMemberList {
	if l == nil {
		return nil
	}
	out := &view.ClusterMemberList{Epoch: l.Epoch, EffectiveAt: clusterTime(l.EffectiveAt), Members: make([]view.ClusterMember, 0, len(l.Members))}
	for _, m := range l.Members {
		out.Members = append(out.Members, view.ClusterMember{ID: m.ID, UpstreamAddr: m.UpstreamAddr, InternalAddr: m.InternalAddr})
	}
	return out
}

func clusterTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

// FromClusterErrorToHTTPResponse is the body of an internal call's refusal.
func FromClusterErrorToHTTPResponse(code string) []byte {
	b, _ := json.Marshal(view.ClusterError{Error: code})
	return b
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

// FromClusterStatusResponseEntityToHTTPResponse answers GET
// /admin/v1/cluster. Lists are never null.
func FromClusterStatusResponseEntityToHTTPResponse(s *entity.ClusterStatus) []byte {
	out := view.AdminCluster{
		Self:      view.AdminClusterSelf{InstanceID: s.Self.InstanceID, UpstreamAddr: s.Self.UpstreamAddr, InternalAddr: s.Self.InternalAddr, StartedAt: clusterTime(s.Self.StartedAt)},
		Instances: make([]view.AdminClusterInstance, 0, len(s.Instances)),
		Settings: view.AdminClusterSettings{SecretSet: s.Settings.SecretSet, SecretPreviousSet: s.Settings.SecretPreviousSet,
			TrustedProxies: append([]string{}, s.Settings.TrustedProxies...), Stores: make([]view.AdminClusterStore, 0, len(s.Settings.Stores))},
	}
	if l := s.Self.Lease; l != nil {
		out.Self.Node = &view.AdminClusterNode{Number: l.Node, Holder: l.Holder, Pinned: l.Pinned}
	}
	if !s.Now.IsZero() {
		out.Now = clusterTime(s.Now)
	}
	for _, i := range s.Instances {
		out.Instances = append(out.Instances, view.AdminClusterInstance{ID: i.ID, UpstreamAddr: i.UpstreamAddr, StartedAt: clusterTime(i.StartedAt), LastSeen: clusterTime(i.LastSeen), Draining: i.Draining, Self: i.Self})
	}
	for _, st := range s.Settings.Stores {
		out.Settings.Stores = append(out.Settings.Stores, view.AdminClusterStore{Name: st.Name, Storage: st.Storage})
	}
	b, _ := json.Marshal(out)
	return b
}
