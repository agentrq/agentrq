// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addons/teams/teamentity"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
)

// The audit lines of writes to skills and the Pano: each names the action,
// who did it from where, and the ids it touched, and never the content.

// contentAudit is the log, captured while a test runs.
type contentAudit struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (a *contentAudit) Write(p []byte) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.buf.Write(p)
}

func captureContentAudit(t *testing.T) *contentAudit {
	t.Helper()
	a := &contentAudit{}
	old := zlog.Logger
	zlog.Logger = zerolog.New(a)
	t.Cleanup(func() { zlog.Logger = old })
	return a
}

// lines is every audit line of action, in order.
func (a *contentAudit) lines(t *testing.T, action audit.Action) []map[string]any {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []map[string]any
	for _, raw := range bytes.Split(a.buf.Bytes(), []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("a log line is not JSON: %s", raw)
		}
		if m["audit"] == float64(1) && m["action"] == string(action) {
			out = append(out, m)
		}
	}
	return out
}

// want checks the one audit line of action, or its nth with at, has the
// fields want names, with those values.
func (a *contentAudit) want(t *testing.T, action audit.Action, want map[string]any, at ...int) {
	t.Helper()
	lines := a.lines(t, action)
	i := 0
	if len(at) > 0 {
		i = at[0]
	} else if len(lines) != 1 {
		t.Errorf("%d %s lines, want 1: %v", len(lines), action, lines)
		return
	}
	if i >= len(lines) {
		t.Errorf("%d %s lines, want line %d", len(lines), action, i)
		return
	}
	for k, v := range want {
		if got := lines[i][k]; got != v {
			t.Errorf("%s line %d: %s is %v, want %v (line %v)", action, i, k, got, v, lines[i])
		}
	}
	if lines[i]["outcome"] != "success" {
		t.Errorf("%s line %d: outcome %v, want success", action, i, lines[i]["outcome"])
	}
}

// never fails when any line holds one of the texts: content, which only its
// ids should stand for.
func (a *contentAudit) never(t *testing.T, texts ...string) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range texts {
		if bytes.Contains(a.buf.Bytes(), []byte(s)) {
			t.Errorf("the log holds %q, content that must stay out of it", s)
		}
	}
}

// asUser is a person's request to the REST API.
func asUser(ctx context.Context) context.Context {
	return audit.ContextWithClient(ctx, audit.Client{Actor: audit.ActorUser, RequestSource: audit.RequestSourceAPI, UserID: skUserStr, IP: "203.0.113.7"})
}

// asAgent is an agent's call through its workspace's MCP server.
func asAgent(ctx context.Context) context.Context {
	return audit.ContextWithClient(ctx, audit.Client{Actor: audit.ActorAgent, RequestSource: audit.RequestSourceMCP, UserID: skUserStr})
}

func b62(id int64) string { return monoflake.ID(id).String() }

var byContentUser = map[string]any{"actor": audit.ActorUser, "request_source": audit.RequestSourceAPI, "user_id": skUserStr, "ip": "203.0.113.7"}

func with(base map[string]any, more map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(more))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func TestAudit_PanoWrites(t *testing.T) {
	e := newPanoEnv(t)
	log := captureContentAudit(t)
	e.ctx = asUser(context.Background())

	doc := e.save(t, entity.SavePanoDocRequest{Title: "Secret plan", Markdown: "the body text"})
	log.want(t, audit.PanoSave, with(byContentUser, map[string]any{"pano_doc_id": b62(doc.ID), "created": true, "workspace_id": nil}))

	e.ctx = asAgent(context.Background())
	if _, err := e.c.EditPanoDoc(e.ctx, entity.EditPanoDocRequest{UserID: skUserStr, WorkspaceID: skWS, ID: doc.ID, Version: doc.Version, Ops: []entity.PanoEditOp{{Op: "append", Text: " more words"}}}); err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.PanoEdit, map[string]any{"actor": audit.ActorAgent, "request_source": audit.RequestSourceMCP, "user_id": skUserStr,
		"pano_doc_id": b62(doc.ID), "workspace_id": b62(skWS), "created": false})
	if n := len(log.lines(t, audit.PanoSave)); n != 1 {
		t.Errorf("the edit wrote %d more pano.save lines, want none: it is pano.edit", n-1)
	}

	e.ctx = asUser(context.Background())
	cm, err := e.c.AddPanoComment(e.ctx, entity.AddPanoCommentRequest{UserID: skUserStr, ID: doc.ID, Body: "a comment"})
	if err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.PanoComment, with(byContentUser, map[string]any{"pano_doc_id": b62(doc.ID), "comment_id": b62(cm.Comment.ID)}))

	if _, err := e.c.AttachPanoFiles(e.ctx, entity.AttachPanoFilesRequest{UserID: skUserStr, ID: doc.ID, Files: []entity.PanoUpload{{Filename: "notes.txt", Data: b64("file text")}}}); err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.PanoAttach, with(byContentUser, map[string]any{"pano_doc_id": b62(doc.ID), "files": float64(1)}))

	if err := e.c.DeletePanoDoc(e.ctx, entity.DeletePanoDocRequest{UserID: skUserStr, ID: doc.ID}); err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.PanoDelete, with(byContentUser, map[string]any{"pano_doc_id": b62(doc.ID)}))

	// Refused writes are no audit line of success.
	if _, err := e.c.AddPanoComment(e.ctx, entity.AddPanoCommentRequest{UserID: skUserStr, ID: doc.ID, Body: " "}); err == nil {
		t.Fatal("an empty comment was added")
	}
	if n := len(log.lines(t, audit.PanoComment)); n != 1 {
		t.Errorf("%d pano.comment lines after a refusal, want 1", n)
	}
	log.never(t, "Secret plan", "the body text", "more words", "a comment", "file text", "notes.txt")
}

// The sweep is the server's own work: each doc it deletes has a line, with
// the owner named.
func TestAudit_PanoExpire(t *testing.T) {
	e := newPanoEnv(t)
	mine := e.save(t, entity.SavePanoDocRequest{Title: "t", Markdown: "m"})
	theirs := e.save(t, entity.SavePanoDocRequest{UserID: b62(skOther), Title: "t", Markdown: "m"})
	e.save(t, entity.SavePanoDocRequest{Title: "live", Markdown: "m"})
	past := time.Now().UTC().Add(-time.Hour)
	if err := e.db.Model(&model.PanoDoc{}).Where("id IN ?", []int64{mine.ID, theirs.ID}).Update("expires_at", past).Error; err != nil {
		t.Fatal(err)
	}
	log := captureContentAudit(t)
	if n, err := e.c.DeleteExpiredPanoDocs(context.Background()); err != nil || n != 2 {
		t.Fatalf("DeleteExpiredPanoDocs returned %d, %v, want the 2 expired docs", n, err)
	}
	got := map[string]string{}
	for _, l := range log.lines(t, audit.PanoExpire) {
		if l["actor"] != audit.ActorSystem || l["request_source"] != audit.RequestSourceInternal || l["outcome"] != "success" {
			t.Errorf("an expiry line is %v, want the system's, internal", l)
		}
		got[l["pano_doc_id"].(string)], _ = l["user_id"].(string)
	}
	if len(got) != 2 || got[b62(mine.ID)] != skUserStr || got[b62(theirs.ID)] != b62(skOther) {
		t.Errorf("expiry lines name docs and owners %v, want %s by %s and %s by %s", got, b62(mine.ID), skUserStr, b62(theirs.ID), b62(skOther))
	}
}

func TestAudit_SkillWrites(t *testing.T) {
	e := newSkillEnv(t)
	log := captureContentAudit(t)
	e.ctx = asUser(context.Background())

	s := e.save(t, skWS, "deploy", "SKILL.md", md("deploy", "Ship it.")).Skill
	log.want(t, audit.SkillFileSave, with(byContentUser, map[string]any{"skill_id": b62(s.ID), "skill_name": "deploy", "path": "SKILL.md", "workspace_id": b62(skWS), "created": true}))
	e.save(t, skWS, "deploy", "steps.md", "step one")
	log.want(t, audit.SkillFileSave, map[string]any{"path": "steps.md", "created": false}, 1)

	if _, err := e.c.SetSkillEnabled(e.ctx, entity.SetSkillEnabledRequest{WorkspaceID: skWS2, UserID: skUserStr, Name: "deploy", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.SkillEnabledUpdate, with(byContentUser, map[string]any{"skill_id": b62(s.ID), "skill_name": "deploy", "workspace_id": b62(skWS2), "enabled": true}))
	// A switch that does not move writes nothing.
	if _, err := e.c.SetSkillEnabled(e.ctx, entity.SetSkillEnabledRequest{WorkspaceID: skWS2, UserID: skUserStr, Name: "deploy", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if n := len(log.lines(t, audit.SkillEnabledUpdate)); n != 1 {
		t.Errorf("%d skill.enabled_update lines, want 1: the second switch changed nothing", n)
	}

	if _, err := e.c.DeleteSkillFile(e.ctx, entity.DeleteSkillFileRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", Path: "steps.md"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.SkillFileDelete, with(byContentUser, map[string]any{"skill_id": b62(s.ID), "skill_name": "deploy", "path": "steps.md", "workspace_id": b62(skWS)}))

	// Deleted in alpha, it is still on in beta; deleted there, it is gone.
	if err := e.c.DeleteSkill(e.ctx, entity.DeleteSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.SkillDelete, with(byContentUser, map[string]any{"skill_id": b62(s.ID), "workspace_id": b62(skWS), "whole": false}), 0)
	if err := e.c.DeleteSkill(e.ctx, entity.DeleteSkillRequest{WorkspaceID: skWS2, UserID: skUserStr, Name: "deploy"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, audit.SkillDelete, with(byContentUser, map[string]any{"skill_id": b62(s.ID), "workspace_id": b62(skWS2), "whole": true}), 1)

	e.save(t, 0, "review", "SKILL.md", md("review", "Mine."))
	e.importer.res = githubResult(importedSkill("review", "Theirs."), importedSkill("lint", "Lint it.", skillimport.File{Path: "rules.md", Content: []byte("no tabs")}))
	rs, err := e.c.ImportSkills(e.ctx, entity.ImportSkillsRequest{UserID: skUserStr, URL: "https://github.com/obra/superpowers", Overwrite: true})
	if err != nil || len(rs.Imported) != 2 {
		t.Fatalf("the import gave %+v, %v", rs, err)
	}
	for i, sk := range rs.Imported {
		log.want(t, audit.SkillImport, with(byContentUser, map[string]any{"skill_id": b62(sk.ID), "skill_name": sk.Name, "source_repo": "obra/superpowers",
			"replaced": sk.Name == "review", "workspace_id": nil}), i)
	}
	log.never(t, "Ship it.", "step one", "no tabs", "Theirs.")
}

func TestAudit_MoveLegacySkills(t *testing.T) {
	e := newSkillEnv(t)
	files := map[string]string{"SKILL.md": md("tdd", "Test first.")}
	e.legacySkill(t, 10, skWS, "tdd", false, files)
	e.legacySkill(t, 11, skWS2, "tdd", false, files)
	log := captureContentAudit(t)
	if err := e.c.MoveLegacySkills(context.Background()); err != nil {
		t.Fatal(err)
	}
	system := map[string]any{"actor": audit.ActorSystem, "request_source": audit.RequestSourceInternal, "user_id": skUserStr, "skill_name": "tdd"}
	log.want(t, audit.LegacySkillsMove, with(system, map[string]any{"skill_id": b62(10), "workspace_id": b62(skWS), "merged": false}), 0)
	log.want(t, audit.LegacySkillsMove, with(system, map[string]any{"skill_id": b62(11), "workspace_id": b62(skWS2), "merged": true}), 1)
	log.never(t, "Test first.")
}

func TestAudit_TeamSkillWrites(t *testing.T) {
	e := newTeamSkillEnv(t)
	log := captureContentAudit(t)
	e.ctx = asAgent(context.Background())
	team := map[string]any{"team_id": b62(tkTeam), "team_workspace_id": b62(tkBackend)}
	byAgent := with(team, map[string]any{"actor": audit.ActorAgent, "request_source": audit.RequestSourceMCP, "user_id": skUserStr, "workspace_id": b62(skWS)})

	id := e.mustCreate(t, "deploy").Skill.ID
	log.want(t, teamentity.AuditTeamSkillFileSave, with(byAgent, map[string]any{"skill_id": b62(id), "skill_name": "deploy", "path": "SKILL.md", "created": true}), 0)
	if _, err := e.agentSave(skWS, skUserStr, "deploy", "notes.md", "the notes", nil); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamSkillFileSave, with(byAgent, map[string]any{"path": "notes.md", "created": false}), 1)
	if _, err := e.ts.DeleteWorkspaceTeamSkillFile(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy", Path: "notes.md"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamSkillFileDelete, with(byAgent, map[string]any{"skill_id": b62(id), "path": "notes.md"}), 0)

	e.ctx = asUser(context.Background())
	if _, err := e.ts.SetWorkspaceTeamSkill(e.ctx, entity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: id}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditWorkspaceTeamSkillSet, with(byContentUser, map[string]any{"team_id": b62(tkTeam), "skill_id": b62(id), "workspace_id": b62(skWS), "on": false}))
	if _, err := e.ts.SetWorkspaceTeamSkill(e.ctx, entity.SetWorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, SkillID: id, On: true}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditWorkspaceTeamSkillSet, map[string]any{"on": true}, 1)

	// From the team's page, no workspace acts.
	page := e.member(skUser)
	page.SkillID, page.Path = id, "more.md"
	if _, err := e.ts.SaveTeamSkillFile(e.ctx, entity.SaveTeamSkillFileRequest{TeamSkillsRequest: page, Content: "page text"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamSkillFileSave, with(byContentUser, with(team, map[string]any{"skill_id": b62(id), "path": "more.md", "created": false, "workspace_id": nil})), 2)
	if _, err := e.ts.DeleteTeamSkillFile(e.ctx, page); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamSkillFileDelete, with(byContentUser, with(team, map[string]any{"skill_id": b62(id), "path": "more.md", "workspace_id": nil})), 1)

	e.importer.res = githubResult(importedSkill("review", "Review it."))
	rs, err := e.ts.ImportTeamSkills(e.ctx, entity.ImportTeamSkillsRequest{TeamSkillsRequest: e.member(skUser), URL: "https://github.com/obra/superpowers"})
	if err != nil || len(rs.Imported) != 1 {
		t.Fatalf("the import gave %+v, %v", rs, err)
	}
	review := rs.Imported[0].ID
	log.want(t, teamentity.AuditTeamSkillImport, with(byContentUser, with(team, map[string]any{"skill_id": b62(review), "skill_name": "review", "source_repo": "obra/superpowers", "replaced": false})))
	del := e.member(skUser)
	del.SkillID = review
	if err := e.ts.DeleteTeamSkill(e.ctx, del); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamSkillDelete, with(byContentUser, with(team, map[string]any{"skill_id": b62(review), "skill_name": "review", "whole": true, "workspace_id": nil})), 0)

	// An agent deleting it opts its workspace out; the last one deletes it.
	e.ctx = asAgent(context.Background())
	if _, err := e.ts.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "deploy"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamSkillDelete, with(byAgent, map[string]any{"skill_id": b62(id), "whole": false}), 1)
	if _, err := e.ts.DeleteWorkspaceTeamSkill(e.ctx, entity.WorkspaceTeamSkillRequest{WorkspaceID: skForgn, UserID: skOtherStr, Name: "deploy"}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditTeamSkillDelete, map[string]any{"skill_id": b62(id), "workspace_id": b62(skForgn), "whole": true}, 2)

	e.ctx = asUser(context.Background())
	own := e.save(t, skWS, "lint", "SKILL.md", md("lint", "Lint it.")).Skill
	if _, err := e.ts.GiveSkillToTeam(e.ctx, entity.GiveSkillToTeamRequest{WorkspaceID: skWS, UserID: skUserStr, Name: "lint", TeamWorkspaceID: tkBackend}); err != nil {
		t.Fatal(err)
	}
	log.want(t, teamentity.AuditSkillGiveToTeam, with(byContentUser, with(team, map[string]any{"skill_id": b62(own.ID), "skill_name": "lint", "workspace_id": b62(skWS)})))
	log.never(t, "the notes", "page text", "Review it.", "Lint it.")
	if strings.Contains(log.buf.String(), `"content"`) {
		t.Error("a line has a content field")
	}
}
