// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailing

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/rs/zerolog"
	zlog "github.com/rs/zerolog/log"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/addon/addontest"
	"github.com/agentrq/agentrq/backend/internal/controller/maildelivery"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/appadmins"
	"github.com/agentrq/agentrq/backend/internal/repository/mailfailures"
	"github.com/agentrq/agentrq/backend/internal/repository/mailings"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
	"github.com/agentrq/agentrq/backend/internal/service/smtp/smtptest"
)

type conn struct{ db *gorm.DB }

func (c conn) Conn(context.Context) *gorm.DB { return c.db }
func (conn) Close(context.Context)           {}

const adminID = 7

var bg = context.Background()

// syncBuffer is what was logged.
type syncBuffer struct {
	mu  chan struct{}
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu <- struct{}{}
	defer func() { <-b.mu }()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu <- struct{}{}
	defer func() { <-b.mu }()
	return b.buf.String()
}

func logged(t *testing.T) *syncBuffer {
	t.Helper()
	b := &syncBuffer{mu: make(chan struct{}, 1)}
	before := zlog.Logger
	zlog.Logger = zerolog.New(b)
	t.Cleanup(func() { zlog.Logger = before })
	return b
}

// world is a database, a mail catcher and the accounts, shared by the servers
// a test starts on it.
type world struct {
	t     *testing.T
	db    *gorm.DB
	mails *smtptest.Catcher
	ids   atomic.Int64
}

func address(id int64) string { return fmt.Sprintf("person%d@example.com", id) }

func open(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{TranslateError: true, QueryFields: true, Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// forEachWorld runs fn on SQLite and, when AGENTRQ_TEST_POSTGRES_DSN is set,
// on Postgres, each with accounts people and an admin with an address.
func forEachWorld(t *testing.T, accounts int, fn func(t *testing.T, w *world)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agentrq.db")
	dbs := map[string]*gorm.DB{"sqlite": open(t, sqlite.Open("file:"+path+"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_txlock=immediate"))}
	if dsn := os.Getenv("AGENTRQ_TEST_POSTGRES_DSN"); dsn != "" {
		admin := open(t, postgres.Open(dsn))
		name := fmt.Sprintf("mailing_ctrl_%d", time.Now().UnixNano())
		if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { admin.Exec("DROP DATABASE " + name + " WITH (FORCE)") })
		dbs["postgres"] = open(t, postgres.Open(dsn+" dbname="+name))
	}
	for name, db := range dbs {
		store := addontest.Accounts{}
		if err := errors.Join(store.Migrate(db), db.AutoMigrate(&model.Mailing{}, &model.MailingDelivery{}, &model.MailingPace{}, &model.MailFailure{}, &model.AppAdmin{}, &model.AccountSetting{})); err != nil {
			t.Fatalf("%s: migrate: %v", name, err)
		}
		for i := range accounts {
			if err := store.Create(db, addon.Account{ID: int64(100 + i), Email: address(int64(100 + i))}); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Create(&model.AppAdmin{ID: adminID, Email: "admin@example.com"}).Error; err != nil {
			t.Fatal(err)
		}
		t.Run(name, func(t *testing.T) {
			w := &world{t: t, db: db, mails: smtptest.New(t)}
			w.ids.Store(1000)
			fn(t, w)
		})
	}
}

// server is one instance: its own controller on the shared database.
func (w *world) server(setUp bool) *controller {
	sender := maildelivery.New(maildelivery.Params{
		SMTP:     smtp.New(smtp.Config{Enabled: true, Host: "127.0.0.1", Port: w.mails.Port(), Username: "u", Password: "p", From: "noreply@example.com"}),
		SetUp:    setUp,
		Failures: mailfailures.New(conn{w.db}),
		Admins:   appadmins.New(conn{w.db}),
	})
	repo := mailings.New(conn{w.db}, func() addon.Accounts { return addontest.Accounts{} })
	return New(Params{
		Mail: sender, Repository: repo, NextID: func() int64 { return w.ids.Add(1) }, SetUp: setUp,
		Secret: "secret", BaseURL: "https://agentrq.example.com",
		KeptOut: func(context.Context, int64) bool { return false },
	}).(*controller)
}

var text = entity.MailingText{Kind: entity.MailingTerms, Subject: "New terms", Body: "They start in January.\n\nRead https://example.com/terms."}

// started is a mailing of text, tested and started, its test taken out of the
// catcher.
func (w *world) started(c *controller) entity.Mailing {
	w.t.Helper()
	tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: text})
	if err != nil {
		w.t.Fatal(err)
	}
	m, err := c.Send(bg, adminID, tested.ID)
	if err != nil {
		w.t.Fatal(err)
	}
	w.mails.Forget()
	return m
}

// sendAll takes steps with no wait for the pace until nothing is due.
func (w *world) sendAll(servers ...*controller) {
	w.t.Helper()
	for i := 0; ; i++ {
		due, err := servers[0].repo.Due(bg, _unclearAfter)
		if err != nil {
			w.t.Fatal(err)
		}
		if !due {
			return
		}
		if i > 200 {
			w.t.Fatal("still due")
		}
		w.now()
		servers[i%len(servers)].step(bg)
	}
}

// now has the next slot due.
func (w *world) now() {
	w.t.Helper()
	if err := w.db.Model(&model.MailingPace{}).Where("id = ?", 1).Update("next_at", 0).Error; err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) counts(c *controller) entity.Mailing {
	w.t.Helper()
	o, err := c.Overview(bg, adminID)
	if err != nil || len(o.Mailings) != 1 {
		w.t.Fatalf("%+v, %v", o, err)
	}
	return o.Mailings[0]
}

func (w *world) is(c *controller, sent, open, failed, unsure int64) {
	w.t.Helper()
	m := w.counts(c)
	if got, want := []int64{m.Sent, m.Open, m.Failed, m.Unsure}, []int64{sent, open, failed, unsure}; !slices.Equal(got, want) {
		w.t.Errorf("sent, open, failed, unsure = %v, want %v", got, want)
	}
}

func refused(t *testing.T, what string, err error, message string) {
	t.Helper()
	var why *entity.MailingError
	if !errors.As(err, &why) || !strings.Contains(why.Message, message) {
		t.Errorf("%s: %v, want %q", what, err, message)
	}
}

// Nothing goes to everyone before its text went to the admin.
func TestNothingIsSentWithoutATestToOneself(t *testing.T) {
	forEachWorld(t, 3, func(t *testing.T, w *world) {
		log := logged(t)
		c := w.server(true)
		_, err := c.Send(bg, adminID, 1001)
		refused(t, "no test", err, "Send yourself a test")
		tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: adminID, To: "other@example.com", Mail: text})
		if err != nil || tested.SentTo != "admin@example.com" || tested.Recipients != 3 {
			t.Fatalf("an admin's test goes to their own address: %+v, %v", tested, err)
		}
		if got := w.mails.Recipients(); !slices.Equal(got, []string{"admin@example.com"}) {
			t.Fatalf("the test went to %v", got)
		}
		_, err = c.Send(bg, entity.SuperAdminID, tested.ID)
		refused(t, "another admin's test", err, "Send yourself a test")
		m, err := c.Send(bg, adminID, tested.ID)
		if err != nil || m.Recipients != 3 || m.Open != 3 || m.Kind != entity.MailingTerms {
			t.Fatalf("%+v, %v", m, err)
		}
		_, err = c.Send(bg, adminID, tested.ID)
		refused(t, "twice", err, "being sent already")
		if len(c.wake) != 1 {
			t.Error("the sender was not woken")
		}
		for _, want := range []string{`"action":"admin.mailing_test.send"`, `"action":"admin.mailing.send"`, `"kind":"terms"`, `"recipients":3`} {
			if !strings.Contains(log.String(), want) {
				t.Errorf("no %s in the audit lines: %s", want, log.String())
			}
		}
		if strings.Contains(log.String(), "@example.com") {
			t.Errorf("an address is logged: %s", log.String())
		}
	})
}

func TestEveryAccountGetsItOnceFromTwoServers(t *testing.T) {
	forEachWorld(t, 12, func(t *testing.T, w *world) {
		log := logged(t)
		a, b := w.server(true), w.server(true)
		if err := a.SetRate(bg, MaxPerMinute); err != nil {
			t.Fatal(err)
		}
		w.started(a)
		ctx, cancel := context.WithCancel(bg)
		done := []<-chan struct{}{a.Run(ctx), b.Run(ctx)}
		deadline := time.Now().Add(60 * time.Second)
		for w.counts(a).Sent < 12 {
			if time.Now().After(deadline) {
				t.Fatalf("after a minute: %+v", w.counts(a))
			}
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
		<-done[0]
		<-done[1]
		var want []string
		for i := range int64(12) {
			want = append(want, address(100+i))
		}
		if got := w.mails.Recipients(); !slices.Equal(got, want) {
			t.Errorf("sent to %v, want each of %v once", got, want)
		}
		if first := w.mails.Messages()[0].Data; !strings.Contains(first, "Subject: New terms") || !strings.Contains(first, "text/html") ||
			!strings.Contains(first, `href=3D"https://example.com/terms"`) {
			t.Errorf("the email:\n%s", first)
		}
		w.is(a, 12, 0, 0, 0)
		if strings.Contains(log.String(), "@example.com") {
			t.Errorf("an address is logged: %s", log.String())
		}
	})
}

// A server started again carries on, and one that died holding an email leaves
// it unclear.
func TestARestartCarriesOnAndResendsNothing(t *testing.T) {
	forEachWorld(t, 4, func(t *testing.T, w *world) {
		first := w.server(true)
		w.started(first)
		first.step(bg)
		w.now()
		// The second email is claimed, and its server is gone before an outcome.
		if claim, err := first.repo.Claim(bg); err != nil || claim == nil {
			t.Fatal(claim, err)
		}
		again := w.server(true)
		w.sendAll(again)
		if got := w.mails.Recipients(); !slices.Equal(got, []string{address(100), address(102), address(103)}) {
			t.Errorf("sent to %v", got)
		}
		if err := w.db.Model(&model.MailingDelivery{}).Where("state = ?", model.DeliverySending).Update("claimed_at", 1).Error; err != nil {
			t.Fatal(err)
		}
		w.is(again, 3, 0, 0, 1)
	})
}

func TestTheRateHoldsForEveryServerTogether(t *testing.T) {
	forEachWorld(t, 3, func(t *testing.T, w *world) {
		a, b := w.server(true), w.server(true)
		w.started(a)
		if wait := a.step(bg); wait != 0 {
			t.Errorf("after sending, wait %v", wait)
		}
		for _, c := range []*controller{a, b} {
			if wait := c.step(bg); wait != _idle {
				t.Errorf("at 10 a minute the next is 6 s away, waited %v", wait)
			}
		}
		if got := w.mails.Recipients(); len(got) != 1 {
			t.Errorf("sent %v at once", got)
		}
	})
}

func TestWhatBecomesOfAnEmail(t *testing.T) {
	forEachWorld(t, 4, func(t *testing.T, w *world) {
		log := logged(t)
		c := w.server(true)
		w.started(c)
		w.mails.Refuse(address(100), "550 no such person "+address(100))
		w.mails.Refuse(address(101), "450 try "+address(101)+" later")
		w.mails.Silent(address(102))
		w.sendAll(c)
		w.is(c, 1, 1, 1, 1)
		// Refused for a while, it is tried again, and given up after the last.
		for range _laterDelays {
			if err := w.db.Model(&model.MailingDelivery{}).Where("user_id = ?", 101).Update("not_before", 0).Error; err != nil {
				t.Fatal(err)
			}
			w.sendAll(c)
		}
		w.is(c, 1, 0, 2, 1)
		if got := w.mails.Recipients(); !slices.Equal(got, []string{address(102), address(103)}) {
			t.Errorf("one with no answer is sent once: %v", got)
		}
		if strings.Contains(log.String(), "@example.com") {
			t.Errorf("an address is logged: %s", log.String())
		}
	})
}

// A fault of the mail server is nobody's: nothing fails, and all of it goes
// once the server takes mail again.
func TestAMailServerAtFaultFailsNobody(t *testing.T) {
	forEachWorld(t, 2, func(t *testing.T, w *world) {
		c := w.server(true)
		w.started(c)
		w.mails.MailSays("451 too many messages")
		c.step(bg)
		w.is(c, 0, 2, 0, 0)
		var p model.MailingPace
		if err := w.db.First(&p, 1).Error; err != nil {
			t.Fatal(err)
		}
		if _, wait, err := c.repo.TakeSlot(bg); err != nil || wait < _faultPause-10*time.Second {
			t.Errorf("no pause after a fault: %v, %v", wait, err)
		}
		w.mails.MailSays("")
		// The other account's goes first; the one that met the fault waits.
		w.now()
		c.step(bg)
		w.is(c, 1, 1, 0, 0)
		if err := w.db.Model(&model.MailingDelivery{}).Where("state = ?", model.DeliveryOpen).Update("not_before", 0).Error; err != nil {
			t.Fatal(err)
		}
		w.sendAll(c)
		w.is(c, 2, 0, 0, 0)
	})
}

func TestADeletedAccountAndABadAddressAndAStop(t *testing.T) {
	forEachWorld(t, 4, func(t *testing.T, w *world) {
		log := logged(t)
		c := w.server(true)
		m := w.started(c)
		now := time.Now()
		if err := (addontest.Accounts{}).MarkDeleted(w.db, addon.Account{ID: 100, Email: "100@deleted", DeletedAt: &now}); err != nil {
			t.Fatal(err)
		}
		if err := (addontest.Accounts{}).UpdateProfile(w.db, addon.Account{ID: 101, Email: "not an address"}); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			w.now()
			c.step(bg)
		}
		w.is(c, 1, 1, 1, 0)
		if err := c.Stop(bg, m.ID); err != nil {
			t.Fatal(err)
		}
		w.sendAll(c)
		w.is(c, 1, 1, 1, 0)
		if got := w.counts(c); got.StoppedAt.IsZero() || got.Recipients != 4 {
			t.Errorf("%+v", got)
		}
		if got := w.mails.Recipients(); !slices.Equal(got, []string{address(102)}) {
			t.Errorf("sent to %v", got)
		}
		if err := c.Stop(bg, 1); !errors.Is(err, entity.ErrNotFound) {
			t.Errorf("stopping nothing: %v", err)
		}
		if !strings.Contains(log.String(), `"action":"admin.mailing.stop"`) {
			t.Errorf("no stop line: %s", log.String())
		}
	})
}

func TestWhatIsRefused(t *testing.T) {
	forEachWorld(t, 0, func(t *testing.T, w *world) {
		c := w.server(true)
		for what, tc := range map[string]struct {
			change func(*entity.MailingText)
			want   string
		}{
			"no kind":       {func(m *entity.MailingText) { m.Kind = "offers" }, "Choose"},
			"no subject":    {func(m *entity.MailingText) { m.Subject = "  " }, "Enter a subject"},
			"no text":       {func(m *entity.MailingText) { m.Body = "\r\n" }, "Enter a subject"},
			"two lines":     {func(m *entity.MailingText) { m.Subject = "a\nBcc: b@example.com" }, "one line"},
			"not text":      {func(m *entity.MailingText) { m.Body = "a\x00" }, "plain text"},
			"long subject":  {func(m *entity.MailingText) { m.Subject = strings.Repeat("é", 201) }, "200"},
			"long text":     {func(m *entity.MailingText) { m.Body = strings.Repeat("é", 20001) }, "20,000"},
			"nobody at all": {func(*entity.MailingText) {}, ""},
		} {
			m := text
			tc.change(&m)
			_, err := c.Preview(m)
			if tc.want == "" {
				if err != nil {
					t.Errorf("%s: %v", what, err)
				}
				continue
			}
			refused(t, what, err, tc.want)
			_, err = c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: m})
			refused(t, what, err, tc.want)
		}
		refused(t, "too fast", c.SetRate(bg, MaxPerMinute+1), "1 to 600")
		refused(t, "not at all", c.SetRate(bg, 0), "1 to 600")

		off := w.server(false)
		_, err := off.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: text})
		refused(t, "no mail server", err, "not set up")
		_, err = off.Send(bg, adminID, 1)
		refused(t, "no mail server", err, "not set up")

		_, err = c.Test(bg, entity.TestMailingRequest{AdminID: entity.SuperAdminID, To: "nonsense", Mail: text})
		refused(t, "no address for the test", err, "valid email address")
		tested, err := c.Test(bg, entity.TestMailingRequest{AdminID: entity.SuperAdminID, To: "Root <root@example.com>", Mail: text})
		if err != nil || tested.SentTo != "root@example.com" || tested.Recipients != 0 {
			t.Fatalf("%+v, %v", tested, err)
		}
		_, err = c.Send(bg, entity.SuperAdminID, tested.ID)
		refused(t, "nobody", err, "no account")

		w.mails.Refuse("admin@example.com", "550 no admin@example.com here")
		_, err = c.Test(bg, entity.TestMailingRequest{AdminID: adminID, Mail: text})
		refused(t, "a test that fails", err, "did not go out")
		if strings.Contains(err.Error(), "admin@example.com") {
			t.Errorf("the reason repeats an address: %v", err)
		}
		// A failed test leaves nothing to send.
		var drafts int64
		if w.db.Model(&model.Mailing{}).Where("admin_id = ?", adminID).Count(&drafts); drafts != 0 {
			t.Errorf("%d drafts of a failed test", drafts)
		}
	})
}

// An address ends where the sentence around it goes on.
func TestRenderEndsALinkAtItsSentence(t *testing.T) {
	for written, want := range map[string]string{
		"[https://example.com/a]":            "https://example.com/a",
		"{https://example.com/a}.":           "https://example.com/a",
		"https://example.com/a。次":            "https://example.com/a",
		"（https://example.com/a）、":           "https://example.com/a",
		"“https://example.com/a”":            "https://example.com/a",
		"https://example.com/a…":             "https://example.com/a",
		"https://example.com/a?x[0]=1":       "https://example.com/a?x[0]=1",
		"https://example.com/a?x={y} then":   "https://example.com/a?x={y}",
		"https://example.com/Grüße, and on.": "https://example.com/Grüße",
	} {
		var got []string
		for _, p := range parts(written) {
			if p.Href != "" {
				got = append(got, p.Href)
			}
		}
		if !slices.Equal(got, []string{want}) {
			t.Errorf("%q links %q, want %q", written, got, want)
		}
	}
}

func TestRender(t *testing.T) {
	plain, html := render("A <subject>", "One <b>line</b>\nsee (https://en.example.org/a_(b)) and https://example.com/?x=1&y=2.\n\n\n\nBye: http://example.com/bye!", "")
	if !strings.HasPrefix(plain, "One <b>line</b>\nsee (https://") || !strings.HasSuffix(plain, "-- \n"+_footer+"\n") {
		t.Errorf("text:\n%s", plain)
	}
	for _, want := range []string{
		"<title>A &lt;subject&gt;</title>", "One &lt;b&gt;line&lt;/b&gt;<br>see (",
		`<a href="https://en.example.org/a_%28b%29">https://en.example.org/a_(b)</a>) and `,
		`<a href="https://example.com/?x=1&amp;y=2">https://example.com/?x=1&amp;y=2</a>.</p>`,
		`Bye: <a href="http://example.com/bye">http://example.com/bye</a>!</p>`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("no %q in\n%s", want, html)
		}
	}
	if n := strings.Count(html, "<a "); n != 3 {
		t.Errorf("%d links, want only the three written", n)
	}
	if n := strings.Count(html, "<p "); n != 3 {
		t.Errorf("%d paragraphs", n)
	}
}

// An instance with no mail server set up, as one not yet restarted, leaves the
// rows and the pace to those that have one.
func TestAnInstanceWithoutEmailTakesNothing(t *testing.T) {
	forEachWorld(t, 2, func(t *testing.T, w *world) {
		c := w.server(true)
		w.started(c)
		w.now()
		w.server(false).step(bg)
		var pace model.MailingPace
		var sending int64
		if err := errors.Join(w.db.Limit(1).Find(&pace, "id = ?", 1).Error,
			w.db.Model(&model.MailingDelivery{}).Where("state <> ? OR not_before > 0", model.DeliveryOpen).Count(&sending).Error); err != nil {
			t.Fatal(err)
		}
		if pace.NextAt != 0 || sending != 0 {
			t.Errorf("it took a slot (%d) or %d rows", pace.NextAt, sending)
		}
		w.sendAll(c)
		w.is(c, 2, 0, 0, 0)
	})
}

// An address the server hangs up on spends tries, so it is given up on, and
// each time the pace pauses.
func TestAServerThatHangsUpOnAnAddress(t *testing.T) {
	forEachWorld(t, 1, func(t *testing.T, w *world) {
		logged(t)
		c := w.server(true)
		w.started(c)
		w.mails.HangUp(address(100))
		for try := range len(_laterDelays) + 1 {
			if err := w.db.Model(&model.MailingDelivery{}).Where("user_id = ?", 100).Update("not_before", 0).Error; err != nil {
				t.Fatal(err)
			}
			w.now()
			c.step(bg)
			var pace model.MailingPace
			if err := w.db.First(&pace, "id = ?", 1).Error; err != nil {
				t.Fatal(err)
			}
			// Further off than the pace alone would put the next one.
			if pause := time.Until(time.UnixMicro(pace.NextAt)); pause < _faultPause/2 {
				t.Errorf("try %d: paused for %v", try, pause)
			}
		}
		w.is(c, 0, 0, 1, 0)
	})
}

// A reply about the sender is waited out for longer than a day's quota, and no
// longer: one read wrongly would else be tried for ever.
func TestAHeldEmailIsGivenUpOnInTheEnd(t *testing.T) {
	var waited time.Duration
	for _, d := range _heldDelays {
		waited += d
	}
	if waited < 36*time.Hour {
		t.Errorf("given up after %v, within a day's quota and its reset", waited)
	}
	forEachWorld(t, 1, func(t *testing.T, w *world) {
		logged(t)
		c := w.server(true)
		w.started(c)
		w.mails.Refuse(address(100), "454 Throttling failure: Daily message quota exceeded.")
		again := func() {
			t.Helper()
			if err := w.db.Model(&model.MailingDelivery{}).Where("user_id = ?", 100).Update("not_before", 0).Error; err != nil {
				t.Fatal(err)
			}
			w.now()
			c.step(bg)
		}
		for range len(_heldDelays) {
			again()
		}
		w.is(c, 0, 1, 0, 0)
		// Held often, it still has its tries for a busy mailbox.
		w.mails.Refuse(address(100), "450 4.2.1 busy")
		again()
		w.is(c, 0, 1, 0, 0)
		w.mails.Refuse(address(100), "454 Throttling failure")
		again()
		w.is(c, 0, 0, 1, 0)
	})
}
