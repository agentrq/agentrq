// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/requestbody"
	"github.com/agentrq/agentrq/backend/internal/service/signedin"
)

// filesCrud notes how many bytes of base64 each call's files came with.
type filesCrud struct {
	errPathCrud
	got []int
}

func (f *filesCrud) note(atts []entity.Attachment) {
	f.got = nil
	for _, a := range atts {
		f.got = append(f.got, len(a.Data))
	}
}

func (f *filesCrud) notePano(files []entity.PanoUpload) {
	f.got = nil
	for _, u := range files {
		f.got = append(f.got, len(u.Data))
	}
}

func (f *filesCrud) SavePanoDoc(_ context.Context, rq entity.SavePanoDocRequest) (*entity.SavePanoDocResponse, error) {
	f.notePano(rq.Files)
	return &entity.SavePanoDocResponse{Doc: entity.PanoDoc{ID: 7}}, nil
}

func (f *filesCrud) AttachPanoFiles(_ context.Context, rq entity.AttachPanoFilesRequest) (*entity.AttachPanoFilesResponse, error) {
	f.notePano(rq.Files)
	return &entity.AttachPanoFilesResponse{}, nil
}

func (f *filesCrud) CreateTask(_ context.Context, rq entity.CreateTaskRequest) (*entity.CreateTaskResponse, error) {
	f.note(rq.Task.Attachments)
	return &entity.CreateTaskResponse{Task: entity.Task{ID: 9, WorkspaceID: 1}}, nil
}

func (f *filesCrud) RespondToTask(_ context.Context, rq entity.RespondToTaskRequest) (*entity.RespondToTaskResponse, error) {
	f.note(rq.Attachments)
	return &entity.RespondToTaskResponse{Duplicate: true}, nil
}

func (f *filesCrud) ReplyToTask(_ context.Context, rq entity.ReplyToTaskRequest) (*entity.ReplyToTaskResponse, error) {
	f.note(rq.Attachments)
	return nil, entity.ErrNotFound
}

// filesServer is the task and Pano routes on a real server, behind the holder, for
// whoever sends an Authorization header.
func filesServer(t *testing.T, c *filesCrud) *httptest.Server {
	t.Helper()
	app := fiber.New(fiber.Config{BodyLimit: entity.RequestMaxBytes})
	r := app.Group("/api/v1")
	r.Use(func(c fiber.Ctx) error {
		if c.Get("Authorization") == "" {
			return c.SendStatus(http.StatusUnauthorized)
		}
		signedin.Set(c, errPathUser, errPathUser)
		return c.Next()
	})
	h := &handler{router: r, crud: c, mcpManager: &fakeMCPManager{}, uploads: &Uploads{}}
	if err := h.registerTaskRoutes(); err != nil {
		t.Fatal(err)
	}
	h.registerPanoRoutes()
	s := httptest.NewServer(h.uploads.Handler(adaptor.FiberApp(app)))
	t.Cleanup(s.Close)
	t.Cleanup(func() {
		h.uploads.held.Range(func(any, any) bool { t.Error("a body is still held"); return false })
	})
	return s
}

// reader hides its length, so the request says none.
type reader struct{ io.Reader }

func TestATasksOrADocsFilesMayBeLargerThanAnyOtherBody(t *testing.T) {
	c := &filesCrud{}
	s := filesServer(t, c)
	data := base64.StdEncoding.EncodeToString(make([]byte, entity.AttachmentMaxBytes()))
	files := fmt.Sprintf(`"attachments":[{"filename":"a.bin","data":%q}]`, data)
	doc := fmt.Sprintf(`{"version":1,"title":"t","markdown":"[a](a.bin)","files":[{"filename":"a.bin","data":%q}]}`, data)
	for request, tc := range map[string]struct {
		body string
		want int
	}{
		"POST /api/v1/pano":                          {doc, http.StatusCreated},
		"PUT /API/v1/Pano/7/":                        {doc, http.StatusOK},
		"POST /api/v1/pano/7/attachments":            {doc, http.StatusCreated},
		"POST /api/v1/workspaces/1/tasks":            {`{"task":{"title":"t","createdBy":"human","assignee":"human",` + files + `}}`, http.StatusCreated},
		"POST /API/v1/workspaces/1/Tasks/2/respond/": {`{"response":{"action":"text",` + files + `}}`, http.StatusOK},
		"POST /api/v1/workspaces/1/tasks/2/reply":    {`{"reply":{"text":"hi",` + files + `}}`, http.StatusNotFound},
	} {
		method, path, _ := strings.Cut(request, " ")
		for _, body := range []io.Reader{strings.NewReader(tc.body), reader{strings.NewReader(tc.body)}} {
			c.got = nil
			res, said := importCall(t, method, s.URL+path, body, "Content-Type", "application/json")
			if res.StatusCode != tc.want || len(c.got) != 1 || c.got[0] != len(data) {
				t.Errorf("%s: answered %d %s with files of %v", request, res.StatusCode, said, c.got)
			}
		}
	}
	// A small one is Fiber's to read, as before.
	if res, said := importCall(t, http.MethodPost, s.URL+"/api/v1/workspaces/1/tasks", strings.NewReader(`{"task":{"title":"t","createdBy":"human","assignee":"human","attachments":[{"data":"eA=="}]}}`), "Content-Type", "application/json"); res.StatusCode != http.StatusCreated || len(c.got) != 1 {
		t.Errorf("a small one: answered %d %s", res.StatusCode, said)
	}
}

func TestFilesTooLargeTogetherAreRefused(t *testing.T) {
	c := &filesCrud{}
	s := filesServer(t, c)
	body := strings.Repeat(" ", entity.AttachmentRequestMaxBytes()+1)
	for name, b := range map[string]io.Reader{"says so": strings.NewReader(body), "grows": reader{strings.NewReader(body)}} {
		res, said := importCall(t, http.MethodPost, s.URL+"/api/v1/workspaces/1/tasks/2/reply", b)
		var out struct {
			Error struct{ Message string }
		}
		if err := json.Unmarshal([]byte(said), &out); err != nil || res.StatusCode != http.StatusRequestEntityTooLarge || out.Error.Message != entity.ErrFilesTooLarge.Error() {
			t.Errorf("%s: answered %d %s", name, res.StatusCode, said)
		}
	}
	// No other route takes more than before.
	for _, path := range []string{"/workspaces/1/tasks/2/fork", "/pano/7/comments"} {
		if res, _ := importCall(t, http.MethodPost, s.URL+"/api/v1"+path, strings.NewReader(body[:entity.RequestMaxBytes+1])); res.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("%s answered %d", path, res.StatusCode)
		}
	}
}

// Who is not signed in is told so before their body is read.
func TestFilesAreReadOnlyOfWhoIsSignedIn(t *testing.T) {
	s := filesServer(t, &filesCrud{})
	conn, err := net.Dial("tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "POST /api/v1/workspaces/1/tasks HTTP/1.1\r\nHost: h\r\nContent-Length: %d\r\n\r\n", entity.AttachmentRequestMaxBytes()+1)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("answered %v, %v", res, err)
	}
}

func TestABodyCutShortCreatesNothing(t *testing.T) {
	grace := _uploadGrace
	_uploadGrace = 200 * time.Millisecond
	t.Cleanup(func() { _uploadGrace = grace })
	c := &filesCrud{got: []int{-1}}
	s := filesServer(t, c)
	conn, err := net.Dial("tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(conn, "POST /api/v1/workspaces/1/tasks HTTP/1.1\r\nHost: h\r\nAuthorization: me\r\nContent-Length: %d\r\n\r\n{", entity.RequestMaxBytes+1)
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || res.StatusCode != http.StatusRequestTimeout || c.got[0] != -1 {
		t.Fatalf("answered %v, %v, files %v", res, err, c.got)
	}
}

func TestTakesFiles(t *testing.T) {
	for request, want := range map[string]bool{
		"POST /api/v1/workspaces/1/tasks": true, "POST /api/v1/workspaces/1/tasks/": true, "POST /api/v1/workspaces/1/tasks/2/reply": true, "POST /api/v1/workspaces/1/tasks/2/respond": true,
		"POST /api/v1/workspaces/1": false, "POST /api/v1/workspaces/1/slack": false, "POST /api/v1/workspaces/1/tasks/2": false, "POST /api/v1/workspaces/1/tasks/2/fork": false,
		"POST /api/v1/workspaces/1/tasks/2/reply/3": false, "PUT /api/v1/workspaces/1/tasks": false, "POST /mcp/workspace": false,
		"POST /api/v1/pano": true, "POST /API/v1/Pano/": true, "PUT /api/v1/pano/1": true, "PUT /api/v1/pano/1/": true, "POST /api/v1/pano/1/attachments": true,
		"PUT /api/v1/pano": false, "POST /api/v1/pano/1": false, "POST /api/v1/pano/1/comments": false, "PUT /api/v1/pano/1/attachments": false, "POST /api/v1/pano//attachments": false,
		"POST /api/v1/pano/1/attachments/2": false, "POST /api/v1/pano/1/tasks": false, "POST /api/v1/panorama": false, "PUT /api/v1/panorama/1": false, "PATCH /api/v1/pano/1": false,
	} {
		method, path, _ := strings.Cut(request, " ")
		if takesFiles(method, path) != want {
			t.Errorf("%s: %t", request, !want)
		}
	}
}

// While another's large files are stored, a request with some waits, and is then
// told to try again.
func TestLargeFilesWaitForTheirTurn(t *testing.T) {
	c := &filesCrud{got: []int{-1}}
	s := filesServer(t, c)
	other, err := requestbody.Hold(strings.NewReader(strings.Repeat(" ", entity.RequestMaxBytes+1)), entity.AttachmentRequestMaxBytes())
	if err != nil {
		t.Fatal(err)
	}
	_, leave, err := other.Turn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	for method, path := range map[string]string{http.MethodPost: "/api/v1/workspaces/1/tasks/2/reply", http.MethodPut: "/api/v1/pano/7"} {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		r := httptest.NewRequest(method, path, strings.NewReader(strings.Repeat(" ", entity.RequestMaxBytes+1))).WithContext(ctx)
		r.Header.Set("Authorization", "me")
		w := httptest.NewRecorder()
		s.Config.Handler.ServeHTTP(w, r)
		// The reason tells a doc's page that the doc did not change.
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), entity.ErrLargeFilesBusy.Error()) || !strings.Contains(w.Body.String(), `"reason":"filesBusy"`) || c.got[0] != -1 {
			t.Errorf("%s: answered %d %s, files %v", path, w.Code, w.Body, c.got)
		}
	}
}

// A message's files may come as slowly as the web app waits for: 30 seconds, and
// one more for every 10,000 bytes. An import's may not.
func TestAMessagesFilesMayComeSlowly(t *testing.T) {
	var until []time.Time
	u := &Uploads{}
	h := u.Handler(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		held, _ := u.held.Load(r.Header.Get(_uploadHeader))
		s := held.(upload).body.(*steady)
		s.deadline = func(at time.Time) error { until = append(until, at); return nil }
		_, _ = io.Copy(io.Discard, s)
		if last := until[len(until)-1].Sub(s.start); last < 520*time.Second || last > s.most {
			t.Errorf("after 5 MB there are %v left of %v", last, s.most)
		}
		if s.most != 694*time.Second {
			t.Errorf("the largest request has %v", s.most)
		}
	}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/1/tasks/2/respond", strings.NewReader(strings.Repeat("a", 5<<20))))
	if len(until) == 0 {
		t.Error("nothing was read")
	}
}
