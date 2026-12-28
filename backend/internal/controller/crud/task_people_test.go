// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/golang/mock/gomock"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// Only the ids a task holds are named, each once; one whose account was
// deleted is a former member, with no name or picture.
func TestGetTaskPeople(t *testing.T) {
	e := newMachineTelemetryEnv(t)
	e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(7), int64(10), testUserID).Return(model.Task{ID: 10, CreatedByUserID: 3}, nil)
	e.repo.EXPECT().ListTaskPersonIDs(gomock.Any(), int64(10)).Return([]int64{5, 3, 5}, nil)
	e.repo.EXPECT().SystemListUsers(gomock.Any(), []int64{3, 5}).Return([]model.User{{ID: 3, Name: "Ada", Email: "ada@example.com", Picture: "p.png"}}, nil)

	rs, err := e.controller.GetTaskPeople(context.Background(), entity.GetTaskPeopleRequest{UserID: testUserIDStr, WorkspaceID: 7, TaskID: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []entity.TaskPerson{{ID: 3, Name: "Ada", Picture: "p.png"}, {ID: 5, Former: true}}
	if !slices.Equal(rs.People, want) {
		t.Errorf("people %+v, want %+v", rs.People, want)
	}
}

func TestGetTaskPeople_ReportsAFailedRead(t *testing.T) {
	failed := errors.New("database unavailable")
	for name, expect := range map[string]func(e *machineTelemetryEnv){
		"task": func(e *machineTelemetryEnv) {
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(7), int64(10), testUserID).Return(model.Task{}, failed)
		},
		"ids": func(e *machineTelemetryEnv) {
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(7), int64(10), testUserID).Return(model.Task{ID: 10}, nil)
			e.repo.EXPECT().ListTaskPersonIDs(gomock.Any(), int64(10)).Return(nil, failed)
		},
		"accounts": func(e *machineTelemetryEnv) {
			e.repo.EXPECT().GetTaskRow(gomock.Any(), int64(7), int64(10), testUserID).Return(model.Task{ID: 10}, nil)
			e.repo.EXPECT().ListTaskPersonIDs(gomock.Any(), int64(10)).Return([]int64{3}, nil)
			e.repo.EXPECT().SystemListUsers(gomock.Any(), []int64{3}).Return(nil, failed)
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newMachineTelemetryEnv(t)
			expect(e)
			if _, err := e.controller.GetTaskPeople(context.Background(), entity.GetTaskPeopleRequest{UserID: testUserIDStr, WorkspaceID: 7, TaskID: 10}); !errors.Is(err, failed) {
				t.Errorf("GetTaskPeople returned %v, want the failed read's error", err)
			}
		})
	}
}

func TestExportAccountData_NamesThePeople(t *testing.T) {
	noExportCap(t)
	e := newMachineTelemetryEnv(t)
	expectExportReads(e)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return([]model.Task{{ID: 1, CreatedByUserID: 5}, {ID: 2}}, nil)
	e.repo.EXPECT().ExportMessages(gomock.Any(), []int64{1, 2}).Return([]model.Message{
		{TaskID: 1, Sender: "human", Text: "go", ByUserID: 3},
		{TaskID: 1, Sender: "human", Text: "old"},
	}, nil)
	e.repo.EXPECT().SystemListUsers(gomock.Any(), []int64{3, 5}).Return([]model.User{{ID: 3, Name: "Ada"}}, nil)

	rs, err := e.controller.ExportAccountData(context.Background(), exportRequest())
	if err != nil {
		t.Fatal(err)
	}
	first := rs.Tasks[0]
	if first.CreatedByName != entity.FormerMember || first.Messages[0].PersonName != "Ada" || first.Messages[1].PersonName != "" || rs.Tasks[1].CreatedByName != "" {
		t.Errorf("tasks %+v", rs.Tasks)
	}
}

func TestExportAccountData_ReportsAFailedRead_OfTheNames(t *testing.T) {
	noExportCap(t)
	failed := errors.New("database unavailable")
	e := newMachineTelemetryEnv(t)
	expectExportReads(e)
	e.repo.EXPECT().ExportTasks(gomock.Any(), testUserID, int64(0), exportTaskPage).Return([]model.Task{{ID: 1, CreatedByUserID: 5}}, nil)
	e.repo.EXPECT().ExportMessages(gomock.Any(), []int64{1}).Return(nil, nil)
	e.repo.EXPECT().SystemListUsers(gomock.Any(), []int64{5}).Return(nil, failed)
	if _, err := e.controller.ExportAccountData(context.Background(), exportRequest()); !errors.Is(err, failed) {
		t.Errorf("ExportAccountData returned %v, want the failed read's error", err)
	}
}
