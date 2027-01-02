// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// A reply that carries a card is a message of the conversation: the task
// changed, at its time, and it is counted and is the newest. A supervisor
// that follows changes would otherwise never read it.
func TestTaskChanges_AReplyWithACardIsAMessage(t *testing.T) {
	ctx := context.Background()
	for _, d := range historyDBs(t) {
		t.Run(d.name, func(t *testing.T) {
			task := tcTask(1, tcUser, tcWorkspace, -30)
			msgs := []model.Message{
				tcMessage(101, 1, tcUser, -20, "human", ""),
				tcBy(tcMessage(102, 1, tcUser, 10, "agent", "a2ui"), tcWorkspace),
				tcBy(tcMessage(103, 1, tcUser, 12, "agent", "agent_usage"), tcWorkspace),
			}
			if err := d.db.Create(&task).Error; err != nil {
				t.Fatal(err)
			}
			if err := d.db.Create(&msgs).Error; err != nil {
				t.Fatal(err)
			}
			repo := New(&mockDB{db: d.db})
			for _, self := range []int64{0, tcSelf} {
				tasks, err := repo.ListTaskChanges(ctx, TaskChangesFilter{Since: tcSince, Limit: 10}, tcUser, self)
				if err != nil {
					t.Fatal(err)
				}
				if len(tasks) != 1 || len(tasks[0].Messages) != 1 || tasks[0].Messages[0].ID != 102 {
					t.Errorf("leaving out %d: changes = %+v, want the task with its card's message", self, tasks)
				}
				counts, err := repo.CountNewMessages(ctx, []int64{1}, tcSince, self)
				if err != nil || counts[1] != 1 {
					t.Errorf("leaving out %d: new messages = %v, %v; want 1", self, counts, err)
				}
			}
			newest, err := repo.ListNewestMessages(ctx, []int64{1}, tcSince, tcSelf)
			if err != nil || newest[1].ID != 102 {
				t.Errorf("the newest message = %+v, %v; want the card's", newest, err)
			}
		})
	}
}
