// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package servertest

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// taskAnswer is what the API answers of a task here.
type taskAnswer struct {
	Task struct {
		ID          string           `json:"id"`
		Attachments []fileAnswer     `json:"attachments"`
		Messages    []messagesAnswer `json:"messages"`
	} `json:"task"`
}

type messagesAnswer struct {
	Text        string          `json:"text"`
	Attachments []fileAnswer    `json:"attachments"`
	Metadata    json.RawMessage `json:"metadata"`
}

type fileAnswer struct {
	ID       string `json:"id"`
	Filename string `json:"filename"`
	URL      string `json:"url"`
}

var cardLink = regexp.MustCompile(`http://[^"]+/storage/artifacts/[^"]+`)

// A reset over the API, on both databases: every file's link moves to the new
// id and serves the file there, a file name that reads like the old id's
// links stays, and a reset that fails leaves the workspace as it was.
func TestResetWorkspaceID(t *testing.T) {
	for _, onPostgres := range []bool{false, true} {
		t.Run(fmt.Sprintf("postgres=%v", onPostgres), func(t *testing.T) {
			s := start(t, Options{Postgres: onPostgres})
			oldID := b62(api)
			call := func(method, path, body string) string {
				t.Helper()
				status, answer := s.Call(alice, method, path, body)
				if status < 200 || status > 299 {
					t.Fatalf("%s %s: %d %s", method, path, status, answer)
				}
				return answer
			}
			read := func(link string) (int, string) {
				w := httptest.NewRecorder()
				s.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost"+link[strings.Index(link, "/storage/"):], nil))
				return w.Code, w.Body.String()
			}
			// "hello" and "world", the second under a name like a link's path.
			one := `[{"filename":"a.txt","mimeType":"text/plain","data":"aGVsbG8="}]`
			two := `[{"filename":"a.txt","mimeType":"text/plain","data":"aGVsbG8="},{"filename":"/w-` + oldID + `/b.txt","mimeType":"text/plain","data":"d29ybGQ="}]`
			var ids []string
			for _, files := range []string{`[]`, one, two} {
				var created taskAnswer
				answer := call("POST", "/workspaces/"+oldID+"/tasks", `{"task":{"createdBy":"human","assignee":"human","title":"t","body":"b","attachments":`+files+`}}`)
				if err := json.Unmarshal([]byte(answer), &created); err != nil {
					t.Fatal(err)
				}
				call("POST", "/workspaces/"+oldID+"/tasks/"+created.Task.ID+"/respond", `{"response":{"action":"text","text":"see /w-`+oldID+`/","attachments":`+files+`}}`)
				ids = append(ids, created.Task.ID)
			}
			// The agent's card draws the file its reply carries.
			agent := s.Agent(alice, api)
			if text, refused := agent.Tool("task", "reply", map[string]any{
				"taskId": ids[0], "text": "a card",
				"attachments": []map[string]any{{"filename": "c.png", "mimeType": "image/png", "data": "Y2FyZA=="}},
				"ui": json.RawMessage(`[{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}},` +
					`{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"root","component":"Image","url":"attachment:c.png"}]}}]`),
			}); refused {
				t.Fatal(text)
			}
			tasks := func(workspace string) string {
				t.Helper()
				var all []taskAnswer
				for _, id := range ids {
					var got taskAnswer
					if err := json.Unmarshal([]byte(call("GET", "/workspaces/"+workspace+"/tasks/"+id, "")), &got); err != nil {
						t.Fatal(err)
					}
					all = append(all, got)
				}
				b, _ := json.Marshal(all)
				return string(b)
			}
			links := func(answer string) (out []string) {
				t.Helper()
				var all []taskAnswer
				if err := json.Unmarshal([]byte(answer), &all); err != nil {
					t.Fatal(err)
				}
				for _, a := range all {
					files := a.Task.Attachments
					for _, m := range a.Task.Messages {
						files = append(files, m.Attachments...)
					}
					for _, f := range files {
						if f.URL != "" {
							out = append(out, f.URL)
						}
					}
					// The card's, as it is stored.
					for _, m := range a.Task.Messages {
						out = append(out, cardLink.FindAllString(string(m.Metadata), -1)...)
					}
				}
				if len(out) != 8 {
					t.Fatalf("%d links, want 8: %s", len(out), answer)
				}
				return out
			}
			// An id an agent makes up, under a real file's, holds nothing and
			// stops no reset.
			var carried taskAnswer
			if err := json.Unmarshal([]byte(call("GET", "/workspaces/"+oldID+"/tasks/"+ids[1], "")), &carried); err != nil {
				t.Fatal(err)
			}
			if text, refused := agent.Tool("task", "reply", map[string]any{"taskId": ids[1], "text": "made up",
				"attachments": []map[string]any{{"id": carried.Task.Attachments[0].ID + "/x", "filename": "x", "mimeType": "text/plain"}},
			}); refused {
				t.Fatal(text)
			}
			// A Pano item assigned to a task links it by the workspace's id.
			assignee := func(workspace string) string {
				return "- [ ] do it → [@w](/workspaces/" + workspace + "/tasks/" + ids[0] + ` "notstarted")`
			}
			quoted := "a person's /workspaces/" + oldID + "/ and `/w-" + oldID + "/`"
			body, _ := json.Marshal(map[string]any{"title": "plan", "markdown": assignee(oldID) + "\n\n" + quoted, "ttlDays": 7})
			var doc struct {
				Doc struct {
					ID, Markdown, Excerpt string
					Version               int64
				}
			}
			if err := json.Unmarshal([]byte(call("POST", "/pano", string(body))), &doc); err != nil {
				t.Fatal(err)
			}
			pano := func() {
				t.Helper()
				if err := json.Unmarshal([]byte(call("GET", "/pano/"+doc.Doc.ID, "")), &doc); err != nil {
					t.Fatal(err)
				}
			}
			pano()
			version := doc.Doc.Version
			before := tasks(oldID)

			s.FailDB(func(op string, tx *gorm.DB) error {
				if op == "update" && tx.Statement.Table == "messages" {
					return errors.New("injected")
				}
				return nil
			})
			if status, body := s.Call(alice, "POST", "/workspaces/"+oldID+"/reset-id", ""); status != http.StatusInternalServerError {
				t.Fatalf("a reset that fails answered %d %s", status, body)
			}
			s.FailDB(nil)
			if after := tasks(oldID); after != before {
				t.Errorf("a failed reset left\n%s, want\n%s", after, before)
			}
			for _, link := range links(before) {
				if status, _ := read(link); status != http.StatusOK {
					t.Errorf("after a failed reset %s answers %d", link, status)
				}
			}

			var reset struct{ ID string }
			if err := json.Unmarshal([]byte(call("POST", "/workspaces/"+oldID+"/reset-id", "")), &reset); err != nil || reset.ID == oldID || reset.ID == "" {
				t.Fatalf("the new id is %q, %v", reset.ID, err)
			}
			if status, _ := s.Call(alice, "GET", "/workspaces/"+oldID, ""); status != http.StatusNotFound {
				t.Errorf("the old id answers %d", status)
			}
			pano()
			// The status is the task's now, which the reply set.
			if got, _, _ := strings.Cut(doc.Doc.Markdown, "\n"); !strings.HasPrefix(got, strings.TrimSuffix(assignee(reset.ID), ` "notstarted")`)) {
				t.Errorf("the assigned item reads %q", got)
			}
			if !strings.HasSuffix(doc.Doc.Markdown, quoted) || doc.Doc.Version != version+1 || !strings.Contains(doc.Doc.Excerpt, reset.ID) {
				t.Errorf("after a reset the doc is version %d, was %d: %q, excerpt %q", doc.Doc.Version, version, doc.Doc.Markdown, doc.Doc.Excerpt)
			}
			after := tasks(reset.ID)
			if want := strings.ReplaceAll(before, "/artifacts/w-"+oldID+"/", "/artifacts/w-"+reset.ID+"/"); after != want {
				t.Errorf("a reset left\n%s, want\n%s", after, want)
			}
			for i, link := range links(after) {
				if status, body := read(link); status != http.StatusOK || body != "hello" && body != "world" && body != "card" {
					t.Errorf("%s answers %d %q", link, status, body)
				}
				if status, _ := read(links(before)[i]); status != http.StatusNotFound {
					t.Errorf("the old link answers %d", status)
				}
			}
		})
	}
}
