// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package base

import (
	"context"
	"slices"
	"testing"

	"github.com/agentrq/agentrq/backend/internal/data/attribution"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"gorm.io/datatypes"
)

// The rows a signed-in person's request writes say who they are, and no other
// row does.
func TestTheRowsSayWhichPerson(t *testing.T) {
	const ada, bo = int64(7), int64(8)
	for name, r := range editRepos(t) {
		t.Run(name, func(t *testing.T) {
			background := context.Background()
			db := r.conn(background)
			if err := db.Migrator().DropTable(&model.TaskStateTransition{}, &model.Message{}, &model.Task{}); err != nil {
				t.Fatal(err)
			}
			if err := db.AutoMigrate(&model.Workspace{}, &model.MergedWorkspace{}, &model.Task{}, &model.Message{}, &model.TaskStateTransition{}, &model.AccountLeaver{}, &model.AccountDeletion{}); err != nil {
				t.Fatal(err)
			}
			asAda, asBo := attribution.WithPerson(background, ada), attribution.WithPerson(background, bo)
			agent := attribution.WithWorkspace(asAda, 3)

			task, err := r.CreateTask(asAda, model.Task{ID: 10, Status: "notstarted"})
			if err != nil || task.CreatedByUserID != ada {
				t.Fatalf("created by %d, %v", task.CreatedByUserID, err)
			}
			if theirs, err := r.CreateTask(agent, model.Task{ID: 11}); err != nil || theirs.CreatedByUserID != 0 {
				t.Errorf("an agent's task is created by %d, %v", theirs.CreatedByUserID, err)
			}
			// A fork's copies keep who wrote them, and gain nobody.
			with, err := r.CreateTaskWithMessages(asBo, model.Task{ID: 12}, []model.Message{{ID: 120, TaskID: 12, Sender: "human", ByUserID: ada}, {ID: 121, TaskID: 12, Sender: "human"}})
			if err != nil || with.CreatedByUserID != bo {
				t.Errorf("a task with messages is created by %d, %v", with.CreatedByUserID, err)
			}

			by := func(id int64) int64 {
				t.Helper()
				var m model.Message
				if err := db.First(&m, id).Error; err != nil {
					t.Fatal(err)
				}
				return m.ByUserID
			}
			card := datatypes.JSON(`{"status":"pending"}`)
			for _, m := range []struct {
				ctx context.Context
				msg model.Message
			}{
				{asBo, model.Message{ID: 1, TaskID: 10, Sender: "human"}},
				{asBo, model.Message{ID: 2, TaskID: 10, Sender: "agent", Metadata: card}},
				{background, model.Message{ID: 3, TaskID: 10, Sender: "human"}},
				{asBo, model.Message{ID: 4, TaskID: 10, Sender: "agent", Metadata: card}},
			} {
				if err := r.CreateMessage(m.ctx, m.msg); err != nil {
					t.Fatal(err)
				}
			}
			if by(120) != ada || by(121) != 0 || by(1) != bo || by(2) != 0 || by(3) != 0 {
				t.Errorf("messages by %d, %d, %d, %d, %d", by(120), by(121), by(1), by(2), by(3))
			}

			answer := func(status string) func(map[string]any) error {
				return func(m map[string]any) error { m["status"] = status; return nil }
			}
			// A change that is no answer leaves who answered.
			mark := func(ctx context.Context, status string, want int64) {
				t.Helper()
				m, err := r.MergeMessageMetadata(ctx, 10, 2, answer(status))
				if err != nil || by(2) != want || m.ByUserID != want {
					t.Errorf("after %s the card is by %d and %d, want %d: %v", status, by(2), m.ByUserID, want, err)
				}
			}
			// A kept answer is written on the agent's connection.
			mark(attribution.WithWorkspace(attribution.WithAnswer(background, bo), 3), "allow", bo)
			mark(agent, "allow", bo)
			mark(agent, "pending", 0)
			mark(attribution.WithAnswer(asBo, ada), "deny", ada)
			// A verdict the server puts in a person's place is nobody's.
			mark(agent, "cancel", 0)
			mark(attribution.WithAnswer(background, 0), "allow", 0)

			if err := r.AnswerCard(asAda, 10, 4, func(model.Message) (model.Message, []byte, error) {
				return model.Message{ID: 5, TaskID: 10, Sender: "human"}, []byte(`{"name":"approve"}`), nil
			}); err != nil {
				t.Fatal(err)
			}
			if by(4) != ada || by(5) != ada {
				t.Errorf("a clicked card is by %d and its reply by %d, want %d", by(4), by(5), ada)
			}

			if _, err := r.UpdateTask(asBo, model.Task{ID: 10, Status: "ongoing"}, "Status"); err != nil {
				t.Fatal(err)
			}
			transitions, err := r.ListTaskStateTransitions(background, 10)
			if err != nil {
				t.Fatal(err)
			}
			changed := map[model.TaskState]int64{}
			for _, tr := range transitions {
				changed[tr.ToState] = tr.ByUserID
			}
			if changed[model.TaskStateFromStatus("ongoing")] != bo || changed[model.TaskStateFromStatus("notstarted")] != ada {
				t.Errorf("status changes by %v", changed)
			}

			ids, err := r.ListTaskPersonIDs(background, 10)
			slices.Sort(ids)
			if err != nil || !slices.Equal(slices.Compact(ids), []int64{ada, bo}) {
				t.Errorf("the task's people are %v, %v", ids, err)
			}
			if err := db.Migrator().DropTable(&model.TaskStateTransition{}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ListTaskPersonIDs(background, 10); err == nil {
				t.Error("a failed read of the status changes was not reported")
			}
			if err := db.Migrator().DropTable(&model.Message{}); err != nil {
				t.Fatal(err)
			}
			if _, err := r.ListTaskPersonIDs(background, 10); err == nil {
				t.Error("a failed read of the messages was not reported")
			}
		})
	}
}
