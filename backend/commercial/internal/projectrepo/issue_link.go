// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

package projectrepo

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/agentrq/agentrq/backend/commercial/internal/projectmodel"
	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	base "github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/linkclass"
	"github.com/mustafaturan/monoflake"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrIssueLinkExists is a link added by hand to an issue that shows it.
var ErrIssueLinkExists = errors.New("the issue already has this link")

// CapIssueLinks names the cap on an issue's links, as ProjectCapReached
// does.
const CapIssueLinks = "issueLinks"

// IssueLinkRow is an issue's link with who added it, the agent and the team
// workspace that wrote it, and the title of the task it was found in while
// that task still works on the issue. A Pano doc's title is the doc's now.
type IssueLinkRow struct {
	projectmodel.IssueLink
	AdderName     string
	AdderPicture  string
	AgentName     string
	WorkspaceName string
	FromTaskTitle string
}

// IssueLinkCopy is what a task working on an issue gives it from a message
// or its body: the links found there, each with its kind, provider, URL or
// target, key, title and writer set. At most Max links per issue, removed
// ones included (0 is no cap).
type IssueLinkCopy struct {
	IssueID int64
	Links   []projectmodel.IssueLink
	Max     int64
	At      time.Time
}

// issueLinkRows selects an issue's links as the page shows them: not removed,
// and no Pano doc that is gone or expired at now.
func issueLinkRows(tx *gorm.DB, now time.Time) *gorm.DB {
	return tx.Model(&projectmodel.IssueLink{}).
		Select("issue_links.id, issue_links.team_id, issue_links.issue_id, issue_links.kind, issue_links.provider, "+
			"issue_links.url, issue_links.target_id, issue_links.key_hash, COALESCE(pano_docs.title, issue_links.title) AS title, "+
			"issue_links.source, issue_links.from_task_id, issue_links.added_by_user_id, issue_links.by_workspace_id, "+
			"issue_links.agent_id, issue_links.removed_at, issue_links.created_at, "+
			"COALESCE(users.name, '') AS adder_name, COALESCE(users.picture, '') AS adder_picture, "+
			"COALESCE(agents.name, '') AS agent_name, COALESCE(btw.name, '') AS workspace_name, "+
			"COALESCE(ft.title, '') AS from_task_title").
		Joins("LEFT JOIN pano_docs ON pano_docs.id = issue_links.target_id AND issue_links.kind = ?", projectmodel.LinkKindPano).
		Joins("LEFT JOIN users ON users.id = issue_links.added_by_user_id").
		Joins("LEFT JOIN agents ON agents.id = issue_links.agent_id AND issue_links.agent_id <> 0").
		Joins("LEFT JOIN workspaces AS bw ON bw.id = issue_links.by_workspace_id AND issue_links.by_workspace_id <> 0").
		Joins("LEFT JOIN workspace_shares AS bws ON bws.team_id = issue_links.team_id AND "+
			"bws.workspace_id = CASE WHEN bw.fork_of_id <> 0 THEN bw.fork_of_id ELSE bw.id END").
		Joins("LEFT JOIN team_workspaces AS btw ON btw.id = bws.team_workspace_id").
		Joins("LEFT JOIN tasks AS ft ON ft.id = issue_links.from_task_id AND issue_links.from_task_id <> 0 AND ft.issue_id = issue_links.issue_id").
		Where("issue_links.removed_at IS NULL AND (issue_links.kind <> ? OR pano_docs.expires_at > ?)", projectmodel.LinkKindPano, now)
}

// ListIssueLinks is an issue's links, oldest first, without removed ones or
// docs gone or expired by now.
func (r *repository) ListIssueLinks(ctx context.Context, issueID int64, now time.Time) ([]IssueLinkRow, error) {
	rows := []IssueLinkRow{}
	err := issueLinkRows(r.conn(ctx), now).Where("issue_links.issue_id = ?", issueID).
		Order("issue_links.created_at ASC, issue_links.id ASC").Scan(&rows).Error
	return rows, err
}

// issueSelf is what names an issue's own page: its team's key and its
// number.
type issueSelf struct {
	ID      int64
	TeamID  int64
	Number  int64
	TeamKey string
}

// ownLinkHash is the key hash of a link to the issue's own page.
func (s issueSelf) ownLinkHash() int64 {
	return linkclass.KeyHash(linkclass.IssueKey(monoflake.ID(s.TeamID).String(), s.TeamKey+"-"+strconv.FormatInt(s.Number, 10)))
}

// sharedDocs locks the Pano docs among links that have not expired at now,
// and returns the titles of those shared with the team, by id. The team's
// row is taken first, as a share's end takes it, so a doc unshared at the
// same time either goes first, and is left out, or waits for this.
func sharedDocs(tx *gorm.DB, teamID int64, links []projectmodel.IssueLink, now time.Time) (map[int64]string, error) {
	var ids []int64
	for _, l := range links {
		if l.Kind == projectmodel.LinkKindPano {
			ids = append(ids, l.TargetID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	if err := base.LockTeam(tx, teamID); err != nil {
		return nil, err
	}
	if err := tx.Model(&model.PanoDoc{}).Where("id IN ? AND expires_at > ?", ids, now).UpdateColumn("id", gorm.Expr("id")).Error; err != nil {
		return nil, err
	}
	var rows []struct {
		ID    int64
		Title string
	}
	if err := tx.Model(&model.PanoDocShare{}).Select("pano_docs.id, pano_docs.title").
		Joins("JOIN pano_docs ON pano_docs.id = pano_doc_shares.doc_id AND pano_docs.expires_at > ?", now).
		Where("pano_doc_shares.team_id = ? AND pano_doc_shares.doc_id IN ?", teamID, ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	titles := make(map[int64]string, len(rows))
	for _, d := range rows {
		titles[d.ID] = d.Title
	}
	return titles, nil
}

// CopyIssueLinks adds to an issue the links a message or a body of one of
// its tasks holds, and returns the issue's team and how many were new. A
// link the issue has, removed or not, stays as it is (ON CONFLICT DO
// NOTHING), so a removed link stays removed; a link to the issue's own page
// is skipped, and so is a Pano doc not shared with the team. The cap counts
// under the issue's row lock, after the team's when a doc is among them.
// Each new link writes a history row, put down to its writer.
func (r *repository) CopyIssueLinks(ctx context.Context, c IssueLinkCopy) (teamID int64, added int, err error) {
	err = r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		self, err := base.First[issueSelf](tx.Model(&projectmodel.Issue{}).Select("issues.id, issues.team_id, issues.number, teams.issue_key AS team_key").
			Joins("JOIN teams ON teams.id = issues.team_id").Where("issues.id = ?", c.IssueID))
		if err != nil {
			return err
		}
		teamID = self.TeamID
		docs, err := sharedDocs(tx, self.TeamID, c.Links, c.At)
		if err != nil {
			return err
		}
		if _, err := lockIssue(tx, self.ID); err != nil {
			return err
		}
		room := int64(-1)
		if c.Max > 0 {
			var n int64
			if err := tx.Model(&projectmodel.IssueLink{}).Where("issue_id = ?", self.ID).Count(&n).Error; err != nil {
				return err
			}
			// An issue over a cap the admin lowered has no room left.
			room = max(c.Max-n, 0)
		}
		own := self.ownLinkHash()
		for _, l := range c.Links {
			if room == 0 {
				break
			}
			if l.KeyHash == own {
				continue
			}
			if l.Kind == projectmodel.LinkKindPano {
				title, ok := docs[l.TargetID]
				if !ok {
					continue
				}
				l.Title = title
			}
			l.TeamID, l.IssueID, l.Source, l.CreatedAt = self.TeamID, self.ID, projectmodel.IssueLinkSourceAuto, c.At
			res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&l)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 {
				continue
			}
			added++
			room--
			who := issueActor{UserID: l.AddedByUserID, WorkspaceID: l.ByWorkspaceID, AgentID: l.AgentID, At: c.At}
			if err := writeIssueActivity(tx, projectmodel.Issue{ID: self.ID, TeamID: self.TeamID}, who, projectmodel.IssueActionLinkAdded, 0, l.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, 0, err
	}
	return teamID, added, nil
}

// AddIssueLink adds a link to a team's issue as a member, l.AddedByUserID,
// unless the issue shows it already (ErrIssueLinkExists). A link removed
// before is shown again, as theirs; a new one counts toward max (0 is no
// cap), under the issue's lock. A Pano doc is linked as on a project: their
// own is shared with the team in the same change (shareAct; shared reports
// a share made), anyone else's must be shared already. A history row
// records it.
func (r *repository) AddIssueLink(ctx context.Context, l projectmodel.IssueLink, max int64, share model.PanoDocShare, shareAct model.TeamManagementActivity, now time.Time) (out IssueLinkRow, shared bool, err error) {
	err = r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if l.Kind == projectmodel.LinkKindPano {
			title, made, err := linkPanoDoc(tx, l.TeamID, l.AddedByUserID, l.TargetID, now, share, shareAct)
			if err != nil {
				return err
			}
			if l.Title == "" {
				l.Title = title
			}
			shared = made
		} else if _, err := base.TeamMember(tx, l.TeamID, l.AddedByUserID); err != nil {
			return err
		}
		iss, err := lockIssue(tx, l.IssueID)
		if err != nil {
			return err
		}
		if iss.TeamID != l.TeamID {
			return base.ErrNotFound
		}
		old, err := base.First[projectmodel.IssueLink](tx.Where("issue_id = ? AND key_hash = ?", l.IssueID, l.KeyHash))
		switch {
		case err == nil && old.RemovedAt == nil:
			return ErrIssueLinkExists
		case err == nil:
			l.ID = old.ID
			back := map[string]any{
				"removed_at": (*time.Time)(nil), "source": projectmodel.IssueLinkSourceManual, "added_by_user_id": l.AddedByUserID,
				"by_workspace_id": l.ByWorkspaceID, "agent_id": l.AgentID, "from_task_id": int64(0),
			}
			// The title given now, as for a new link.
			if l.Title != "" {
				back["title"] = l.Title
			}
			if err := tx.Model(&projectmodel.IssueLink{}).Where("id = ?", old.ID).Updates(back).Error; err != nil {
				return err
			}
		case !errors.Is(err, base.ErrNotFound):
			return err
		default:
			if max > 0 {
				var n int64
				if err := tx.Model(&projectmodel.IssueLink{}).Where("issue_id = ?", l.IssueID).Count(&n).Error; err != nil {
					return err
				}
				if n >= max {
					return &ProjectCapReached{Cap: CapIssueLinks, Limit: max}
				}
			}
			l.Source, l.CreatedAt = projectmodel.IssueLinkSourceManual, now
			if err := tx.Create(&l).Error; err != nil {
				return err
			}
		}
		who := issueActor{UserID: l.AddedByUserID, WorkspaceID: l.ByWorkspaceID, AgentID: l.AgentID, At: now}
		if err := writeIssueActivity(tx, iss, who, projectmodel.IssueActionLinkAdded, 0, l.ID); err != nil {
			return err
		}
		out, err = base.First[IssueLinkRow](issueLinkRows(tx, now).Where("issue_links.id = ?", l.ID))
		return err
	})
	if err != nil {
		return IssueLinkRow{}, false, err
	}
	return out, shared, nil
}

// RemoveIssueLink hides a link of a team's issue, as a member: its row
// stays, so the next mention of the link does not bring it back. A history
// row records it. ErrNotFound for a link the issue does not show.
func (r *repository) RemoveIssueLink(ctx context.Context, ch IssueChange, linkID int64) error {
	return r.conn(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := base.TeamMember(tx, ch.TeamID, ch.UserID); err != nil {
			return err
		}
		iss, err := lockIssue(tx, ch.IssueID)
		if err != nil {
			return err
		}
		if iss.TeamID != ch.TeamID {
			return base.ErrNotFound
		}
		res := tx.Model(&projectmodel.IssueLink{}).Where("id = ? AND issue_id = ? AND removed_at IS NULL", linkID, iss.ID).UpdateColumn("removed_at", ch.At)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return base.ErrNotFound
		}
		return writeIssueActivity(tx, iss, issueActor{UserID: ch.UserID, WorkspaceID: ch.ByWorkspaceID, AgentID: attribution.AgentOf(ctx).ID, At: ch.At},
			projectmodel.IssueActionLinkRemoved, linkID, 0)
	})
}
