// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package maildelivery

import (
	"context"
	"errors"
	"net/textproto"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/appadmins"
	"github.com/agentrq/agentrq/backend/internal/repository/mailfailures"
	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
)

type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

// server answers every send with err and keeps where each went.
type server struct {
	err  error
	sent []smtp.SendRequest
}

func (s *server) Send(_ context.Context, req smtp.SendRequest) error {
	s.sent = append(s.sent, req)
	return s.err
}

const (
	adaID  = 7
	goneID = 8
)

func setUp(t *testing.T, on bool) (Controller, *server, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "mail.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.AppAdmin{}, &model.MailFailure{}); err != nil {
		t.Fatal(err)
	}
	deleted := time.Now()
	for _, a := range []model.AppAdmin{{ID: adaID, Email: "ada@example.com"}, {ID: goneID, Email: "gone@example.com", DeletedAt: &deleted}} {
		if err := db.Create(&a).Error; err != nil {
			t.Fatal(err)
		}
	}
	srv := &server{}
	return New(Params{SMTP: srv, SetUp: on, Failures: mailfailures.New(gormConn{db}), Admins: appadmins.New(gormConn{db}), BaseURL: "https://app.example.com"}), srv, db
}

func status(t *testing.T, c Controller) entity.MailStatus {
	t.Helper()
	s, err := c.Status(context.Background(), adaID)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var rejected = &textproto.Error{Code: 554, Msg: "Message rejected: Email address is not verified. Failed the check: person@example.org, <other@example.org>"}

// A failure is kept, since the first one, until an email goes out; no address
// in it or in the error.
func TestSend_KeepsHowItWent(t *testing.T) {
	c, srv, _ := setUp(t, true)
	ctx := context.Background()
	if s := status(t, c); !s.SetUp || !s.FailingSince.IsZero() || s.TestAddress != "ada@example.com" {
		t.Fatalf("before any send: %+v", s)
	}

	srv.err = rejected
	err := c.Send(ctx, smtp.SendRequest{To: []string{"person@example.org"}})
	var reply *textproto.Error
	if !errors.As(err, &reply) || reply.Code != 554 {
		t.Fatalf("Send = %v, want the reply kept behind it", err)
	}
	want := `554 "Message rejected: Email address is not verified. Failed the check: <address>, <<address>>"`
	if err.Error() != want {
		t.Errorf("error %q, want %q", err, want)
	}
	first := status(t, c)
	if first.Reason != want || first.FailingSince.IsZero() || !first.LastFailedAt.Equal(first.FailingSince) {
		t.Fatalf("after a failure: %+v", first)
	}

	time.Sleep(2 * time.Millisecond)
	srv.err = errors.New("dial tcp: connection refused")
	// A request that ended still leaves its failure.
	ended, cancel := context.WithCancel(ctx)
	cancel()
	_ = c.Send(ended, smtp.SendRequest{})
	later := status(t, c)
	if later.Reason != "dial tcp: connection refused" || !later.FailingSince.Equal(first.FailingSince) || !later.LastFailedAt.After(first.LastFailedAt) {
		t.Fatalf("after another: %+v, first %+v", later, first)
	}

	srv.err = nil
	if err := c.Send(ctx, smtp.SendRequest{}); err != nil {
		t.Fatal(err)
	}
	if s := status(t, c); !s.FailingSince.IsZero() || s.Reason != "" {
		t.Errorf("after one went out: %+v", s)
	}
}

// Every email that is only text goes out in the layout too, its text as it was;
// one with HTML of its own keeps it. The icon goes with the HTML, and with a text
// too long to have one there is nothing to show it.
func TestSend_GivesATextItsLayout(t *testing.T) {
	c, srv, _ := setUp(t, true)
	const body = "Workspace: **Garden**\n\nView Task: https://app.example.com/tasks/1"
	for _, req := range []smtp.SendRequest{{Subject: "New Task", Body: body}, {Subject: "News", Body: "text", HTML: "<p>own</p>"}, {Subject: "Long", Body: strings.Repeat("word ", 20_000)}} {
		if err := c.Send(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	if got := srv.sent[0]; got.Body != body || !strings.Contains(got.HTML, ">Workspace: **Garden**</p>") || !strings.Contains(got.HTML, `<a href="https://app.example.com/tasks/1"`) {
		t.Errorf("a text went out as %+v", got)
	}
	if got := srv.sent[1]; got.Body != "text" || got.HTML != "<p>own</p>" {
		t.Errorf("one with HTML went out as %+v", got)
	}
	for i, want := range []int{1, 1, 0} {
		if got := srv.sent[i]; len(got.Images) != want || want == 1 && (got.Images[0].ID != mailhtml.IconID || len(got.Images[0].Data) == 0) {
			t.Errorf("email %d has %d images, want %d", i, len(got.Images), want)
		}
	}
}

func TestRedact_CutsALongReply(t *testing.T) {
	got := redact(errors.New(strings.Repeat("é", 600) + "\xff")).Error()
	if n := len([]rune(got)); n != _maxReason+1 || !strings.HasSuffix(got, "…") {
		t.Errorf("kept %d characters", n)
	}
	if got := redact(errors.New("bad \xff byte")).Error(); got != "bad � byte" {
		t.Errorf("got %q", got)
	}
}

func TestRedact_TheWholeAddress(t *testing.T) {
	got := redact(errors.New("550 mary.o'brien@example.com and a{b}@example.org unavailable")).Error()
	if want := "550 <address> and <address> unavailable"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRedact_AnAddressInBrackets(t *testing.T) {
	got := redact(errors.New("550 ada@[192.0.2.1] and <bo@[IPv6:2001:db8::1]> unavailable")).Error()
	if want := "550 <address> and <<address>> unavailable"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// With no mail server there is nothing to keep, and no test to send.
func TestNotSetUp(t *testing.T) {
	c, srv, _ := setUp(t, false)
	srv.err = errors.New("smtp host is not configured")
	if err := c.Send(context.Background(), smtp.SendRequest{}); err == nil {
		t.Fatal("no error")
	}
	if s := status(t, c); s.SetUp || !s.FailingSince.IsZero() {
		t.Errorf("status %+v", s)
	}
	var refused *entity.TestEmailError
	if _, err := c.SendTest(context.Background(), entity.SendTestEmailRequest{AdminID: adaID}); !errors.As(err, &refused) || len(srv.sent) != 1 {
		t.Errorf("SendTest = %v, sent %d", err, len(srv.sent))
	}
}

func TestSendTest(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		rq   entity.SendTestEmailRequest
		to   string
	}{
		// An admin's test goes to their own address, whatever is asked for.
		{"an admin", entity.SendTestEmailRequest{AdminID: adaID, To: "somebody@example.org"}, "ada@example.com"},
		{"the superadmin", entity.SendTestEmailRequest{AdminID: entity.SuperAdminID, To: " Me <me@example.org> "}, "me@example.org"},
		{"the superadmin, no address", entity.SendTestEmailRequest{AdminID: entity.SuperAdminID}, ""},
		{"a line break", entity.SendTestEmailRequest{AdminID: entity.SuperAdminID, To: "a@example.org\r\nBcc: b@example.org"}, ""},
		{"two addresses", entity.SendTestEmailRequest{AdminID: entity.SuperAdminID, To: "a@example.org, b@example.org"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, srv, _ := setUp(t, true)
			to, err := c.SendTest(ctx, tc.rq)
			if tc.to == "" {
				var refused *entity.TestEmailError
				if !errors.As(err, &refused) || len(srv.sent) != 0 {
					t.Fatalf("SendTest = %q, %v, sent %d", to, err, len(srv.sent))
				}
				return
			}
			if err != nil || to != tc.to || len(srv.sent) != 1 || srv.sent[0].To[0] != tc.to || len(srv.sent[0].To) != 1 {
				t.Fatalf("SendTest = %q, %v, sent %+v", to, err, srv.sent)
			}
		})
	}

	t.Run("refused by the server", func(t *testing.T) {
		c, srv, _ := setUp(t, true)
		srv.err = rejected
		_, err := c.SendTest(ctx, entity.SendTestEmailRequest{AdminID: adaID})
		var refused *entity.TestEmailError
		if !errors.As(err, &refused) || !strings.HasPrefix(refused.Message, `554 "Message rejected`) || strings.Contains(refused.Message, "@") {
			t.Fatalf("SendTest = %v", err)
		}
		if s := status(t, c); s.Reason == "" {
			t.Error("the failed test is not kept")
		}
	})
}

// A deleted or unknown admin gets no test and no status.
func TestAnAdminWhoIsGone(t *testing.T) {
	c, srv, _ := setUp(t, true)
	for _, id := range []int64{goneID, 99} {
		if _, err := c.Status(context.Background(), id); !errors.Is(err, entity.ErrNotFound) {
			t.Errorf("Status(%d) = %v", id, err)
		}
		if _, err := c.SendTest(context.Background(), entity.SendTestEmailRequest{AdminID: id}); !errors.Is(err, entity.ErrNotFound) {
			t.Errorf("SendTest(%d) = %v", id, err)
		}
	}
	if len(srv.sent) != 0 {
		t.Errorf("sent %d", len(srv.sent))
	}
}

// A database that fails leaves sending as it went.
func TestTheDatabaseFails(t *testing.T) {
	c, srv, db := setUp(t, true)
	if err := db.Migrator().DropTable(&model.MailFailure{}); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(context.Background(), smtp.SendRequest{}); err != nil {
		t.Errorf("Send = %v, want the send's own result", err)
	}
	srv.err = rejected
	if err := c.Send(context.Background(), smtp.SendRequest{}); err == nil {
		t.Error("Send lost the failure")
	}
	if _, err := c.Status(context.Background(), adaID); err == nil {
		t.Error("Status gave no error")
	}
	if err := db.Migrator().DropTable(&model.AppAdmin{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Status(context.Background(), adaID); err == nil {
		t.Error("Status gave no error without the admins")
	}
	if _, err := c.SendTest(context.Background(), entity.SendTestEmailRequest{AdminID: adaID}); err == nil {
		t.Error("SendTest gave no error without the admins")
	}
}
