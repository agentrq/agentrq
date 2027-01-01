// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/internal/data/model"
)

// reply posts a message with one attachment on o, and answers it as a task's
// file: a new one with data, or else one named by its id alone.
func (s filing) reply(o ownedTask, id, data string) ownedTask {
	s.t.Helper()
	code, answer := s.Call(1, http.MethodPost, o.path()+"/reply", `{"reply":{"text":"see","attachments":[{"id":"`+id+
		`","filename":"m.txt","mimeType":"text/plain","data":"`+base64.StdEncoding.EncodeToString([]byte(data))+`"}]}}`)
	if code/100 != 2 {
		s.t.Fatalf("replying: %d %s", code, answer)
	}
	var m model.Message
	s.must(s.DB().Where("task_id = ?", monoflake.IDFromBase62(o.id).Int64()).Order("id DESC").First(&m).Error)
	var atts []struct{ ID string }
	s.must(json.Unmarshal(m.Attachments, &atts))
	o.file = atts[0].ID
	return o
}

// A message names its file as a task does: a task under another that names one
// of that task's messages' files by its id leaves it, and the other way round.
func TestAFileAMessageStillNamesStays(t *testing.T) {
	filed(t, func(t *testing.T, s filing) {
		s.AddWorkspace(one, 1, "one")
		schedule := s.task(one, "30 3 15 6 *")
		theirs := s.reply(schedule, "", "notes")
		run := s.run(schedule, 1)
		s.reply(run, theirs.file, "")

		s.delete(run.path())
		s.holds("with the run gone", schedule, theirs)
		if code, got := s.reads(theirs); code != http.StatusOK || got != "notes" {
			t.Errorf("the schedule's message's file reads %d %s", code, got)
		}
	})
}

// A run made a schedule itself hands its files on to its own runs: they are
// the first schedule's, and stay while any of those runs names them, whatever
// between them is gone.
func TestARunOfARunKeepsTheFirstSchedulesFiles(t *testing.T) {
	filed(t, func(t *testing.T, s filing) {
		s.AddWorkspace(one, 1, "one")
		for _, runFirst := range []bool{true, false} {
			schedule := s.task(one, "30 3 15 6 *")
			second := s.run(schedule, 1)
			if code, answer := s.Call(1, http.MethodPut, second.path()+"/scheduled",
				`{"task":{"title":"t","body":"b","assignee":"human","cronSchedule":"30 4 * * *"}}`); code/100 != 2 {
				t.Fatalf("making the run a schedule: %d %s", code, answer)
			}
			last := s.run(second, 1)
			order := []ownedTask{schedule, second}
			if runFirst {
				order = []ownedTask{second, schedule}
			}
			for _, o := range order {
				s.delete(o.path())
			}
			s.holds("while the last run names it", last)
			if code, got := s.reads(last); code != http.StatusOK || got != "notes" {
				t.Errorf("run first %v: the last run reads %d %s", runFirst, code, got)
			}
			s.delete(last.path())
			s.holds("after the last went")
		}
	})
}
