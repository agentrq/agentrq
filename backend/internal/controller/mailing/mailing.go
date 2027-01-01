// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package mailing writes to the accounts: to every one about the service's
// terms, security and what else a person must know, and to those who said yes
// about new features, with a link that takes the yes back. An admin sends a
// text to themselves first, then to the others, a few a minute. Every instance sends,
// and nobody gets a mailing twice: a row is claimed before its email goes out
// and is never claimed again once it may have.
package mailing

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/mailings"
	"github.com/agentrq/agentrq/backend/internal/service/mailhtml"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
	"github.com/agentrq/agentrq/backend/internal/service/security"
	"github.com/agentrq/agentrq/backend/internal/service/smtp"
)

const (
	// MaxPerMinute is the fastest an admin may set.
	MaxPerMinute = 600
	_maxSubject  = 200
	_maxBody     = 20000
	_listed      = 20

	// _idle is how long an instance with nothing to send waits to look again.
	_idle = 5 * time.Second
	// _faultDelay is how long an email waits where the mail server, not its
	// recipient, was at fault, so the others are tried meanwhile, and
	// _faultPause how long none is tried.
	_faultDelay = 5 * time.Minute
	_faultPause = time.Minute
	// _sendTimeout bounds one email, with what is read and written for it.
	_sendTimeout = 2 * time.Minute
	// _unclearAfter is when a claimed email with no outcome is taken to have
	// lost its sender, well past _sendTimeout.
	_unclearAfter = 3 * time.Minute

	// UnsubscribePath is where an unsubscribe link leads on this server.
	UnsubscribePath = "/api/v1/email/unsubscribe"
	// TestToken is the token in a test email's link, which is nobody's: the
	// test goes to an address, and an admin's id may be another's account.
	TestToken = "test"

	_errNotSetUp = "Email is not set up. Turn it on and set an SMTP host, then restart the server."
)

// _laterDelays is how long after each refusal for a while an email is tried
// again; refused after the last one, it failed.
var _laterDelays = []time.Duration{time.Minute, 5 * time.Minute, 15 * time.Minute, time.Hour}

// _heldDelays is the same where the reply spoke of the sender: together longer
// than a day, so a daily quota fails nobody.
var _heldDelays = []time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 3 * time.Hour, 6 * time.Hour, 12 * time.Hour, 24 * time.Hour}

// Mail is the server's mail sender, which also says how sending stands.
type Mail interface {
	smtp.Service
	Status(ctx context.Context, adminID int64) (entity.MailStatus, error)
}

// Controller is the mailings.
type Controller interface {
	Overview(ctx context.Context, adminID int64) (entity.MailingOverview, error)
	// Preview is the email a text makes for the asking admin, and for an
	// account without a name where the text has one.
	Preview(ctx context.Context, adminID int64, rq entity.MailingText) (entity.MailingPreview, error)
	// Test sends a text to the asking admin, and keeps it to send to all.
	Test(ctx context.Context, rq entity.TestMailingRequest) (entity.TestedMailing, error)
	// Send starts sending the admin's tested text id to every account.
	Send(ctx context.Context, adminID, id int64) (entity.Mailing, error)
	// Unsubscribable is whether token is one of the links news carries, and
	// Unsubscribe turns that account's news off: ErrNotFound for any other.
	Unsubscribable(token string) bool
	Unsubscribe(ctx context.Context, token string) error
	// Stop sends no more of a mailing.
	Stop(ctx context.Context, id int64) error
	SetRate(ctx context.Context, perMinute int) error
	// Run sends what is due until ctx ends; the channel closes once it has.
	Run(ctx context.Context) <-chan struct{}
}

// Params are the controller's dependencies.
type Params struct {
	Mail       Mail
	Repository mailings.Repository
	NextID     func() int64
	// SetUp is whether this instance has a mail server to send through.
	SetUp bool
	// Secret signs the unsubscribe links, and BaseURL is where they lead.
	Secret, BaseURL string
	// KeptOut is whether an account is closed or cannot sign in, so no news
	// goes to it.
	KeptOut func(ctx context.Context, userID int64) bool
	// NewsToAll is whether news goes to everybody who has not said no.
	NewsToAll bool
	// NewsSender ends each news email, "" for nobody named, and NewsLacks is
	// why no news may be started, "" for nothing.
	NewsSender, NewsLacks string
}

type controller struct {
	mail   Mail
	repo   mailings.Repository
	nextID func() int64
	setUp  bool
	secret string
	// unsubscribeAt is the address of an unsubscribe link, but for its token.
	unsubscribeAt string
	keptOut       func(ctx context.Context, userID int64) bool
	newsToAll     bool
	newsSender    string
	newsLacks     string
	// wake ends the wait for something to send.
	wake chan struct{}
}

// New returns the controller.
func New(p Params) Controller {
	return &controller{
		mail: p.Mail, repo: p.Repository, nextID: p.NextID, setUp: p.SetUp, wake: make(chan struct{}, 1),
		secret: p.Secret, unsubscribeAt: strings.TrimSuffix(p.BaseURL, "/") + UnsubscribePath + "?token=",
		keptOut: p.KeptOut, newsToAll: p.NewsToAll, newsSender: p.NewsSender, newsLacks: p.NewsLacks,
	}
}

// checked is rq with its subject trimmed and its lines ended alike, refused
// where it cannot be an email.
func checked(rq entity.MailingText) (entity.MailingText, error) {
	rq.Subject = strings.TrimSpace(rq.Subject)
	rq.Body = strings.TrimSpace(strings.ReplaceAll(rq.Body, "\r\n", "\n"))
	var why string
	switch {
	case rq.Kind != entity.MailingTerms && rq.Kind != entity.MailingSecurity && rq.Kind != entity.MailingChange && rq.Kind != entity.MailingNews:
		why = "Choose what the email is about."
	case rq.Subject == "" || rq.Body == "":
		why = "Enter a subject and a text."
	case !utf8.ValidString(rq.Subject) || !utf8.ValidString(rq.Body) || strings.ContainsRune(rq.Body, 0):
		why = "The subject and text must be plain text."
	case strings.ContainsAny(rq.Subject, "\r\n\x00"):
		why = "The subject must be one line."
	case utf8.RuneCountInString(rq.Subject) > _maxSubject:
		why = "The subject may have at most 200 characters."
	case utf8.RuneCountInString(rq.Body) > _maxBody:
		why = "The text may have at most 20,000 characters."
	default:
		why = misplaced(rq)
	}
	if why == "" {
		return rq, nil
	}
	return rq, &entity.MailingError{Message: why}
}

func (c *controller) Preview(ctx context.Context, adminID int64, rq entity.MailingText) (entity.MailingPreview, error) {
	rq, err := checked(rq)
	if err != nil {
		return entity.MailingPreview{}, err
	}
	link := ""
	if rq.Kind == entity.MailingNews {
		// Each account's own link has its token.
		link = c.unsubscribeAt + "…"
	}
	to := func(name string) entity.MailingPreview {
		subject, text, html := render(rq.Subject, rq.Body, name, c.footer(link))
		return entity.MailingPreview{Subject: subject, Text: text, HTML: mailhtml.InPage(html)}
	}
	if !usesName(rq) {
		return to(""), nil
	}
	status, err := c.mail.Status(ctx, adminID)
	if err != nil {
		return entity.MailingPreview{}, err
	}
	name, err := c.nameAt(ctx, status.TestAddress)
	if err != nil {
		return entity.MailingPreview{}, err
	}
	out, without := to(name), to("")
	out.Name, out.WithoutName = name, &without
	return out, nil
}

// nameAt is the first name of the account with this address, "" where there is
// none or the address is "", as the superadmin's.
func (c *controller) nameAt(ctx context.Context, address string) (string, error) {
	if address == "" {
		return "", nil
	}
	full, err := c.repo.NameAt(ctx, address)
	if errors.Is(err, mailings.ErrNotFound) {
		return "", nil
	}
	return firstName(full), err
}

func (c *controller) Overview(ctx context.Context, adminID int64) (entity.MailingOverview, error) {
	status, err := c.mail.Status(ctx, adminID)
	if err != nil {
		return entity.MailingOverview{}, err
	}
	out := entity.MailingOverview{SetUp: status.SetUp, TestAddress: status.TestAddress, NewsToAll: c.newsToAll, NewsLacks: c.newsLacks}
	if out.Recipients, err = c.repo.Recipients(ctx); err != nil {
		return out, err
	}
	if out.NewsRecipients, err = c.repo.Subscribers(ctx); err != nil {
		return out, err
	}
	if out.PerMinute, err = c.repo.PerMinute(ctx); err != nil {
		return out, err
	}
	rows, err := c.repo.List(ctx, _listed, _unclearAfter)
	if err != nil {
		return out, err
	}
	out.Mailings = mapper.FromMailingCountsModelsToEntities(rows)
	return out, nil
}

func (c *controller) Test(ctx context.Context, rq entity.TestMailingRequest) (entity.TestedMailing, error) {
	text, err := checked(rq.Mail)
	if err != nil {
		return entity.TestedMailing{}, err
	}
	status, err := c.mail.Status(ctx, rq.AdminID)
	if err != nil {
		return entity.TestedMailing{}, err
	}
	if !status.SetUp {
		return entity.TestedMailing{}, &entity.MailingError{Message: _errNotSetUp}
	}
	to := status.TestAddress
	if to == "" {
		// The superadmin signs in with a token, which names no address.
		parsed, err := mail.ParseAddress(strings.TrimSpace(rq.To))
		if err != nil {
			return entity.TestedMailing{}, &entity.MailingError{Message: "Enter a valid email address for the test."}
		}
		to = parsed.Address
	}
	link := ""
	if text.Kind == entity.MailingNews {
		link = c.unsubscribeAt + TestToken
	}
	name := ""
	if usesName(text) {
		if name, err = c.nameAt(ctx, status.TestAddress); err != nil {
			return entity.TestedMailing{}, err
		}
	}
	if err := c.mail.Send(ctx, c.message(to, text, name, link)); err != nil {
		return entity.TestedMailing{}, &entity.MailingError{Message: "The test email did not go out: " + err.Error()}
	}
	out := entity.TestedMailing{ID: c.nextID(), SentTo: to}
	if err := c.repo.Draft(ctx, mapper.FromMailingTextEntityToDraftModel(out.ID, rq.AdminID, text)); err != nil {
		return entity.TestedMailing{}, err
	}
	count := c.repo.Recipients
	if text.Kind == entity.MailingNews {
		count = c.repo.Subscribers
	}
	if out.Recipients, err = count(ctx); err != nil {
		return entity.TestedMailing{}, err
	}
	if usesName(text) {
		out.WithoutName = new(int64)
		if err := c.repo.EachName(ctx, text.Kind, func(full string) {
			if firstName(full) == "" {
				*out.WithoutName++
			}
		}); err != nil {
			return entity.TestedMailing{}, err
		}
	}
	audit.SuccessFromContext(ctx, audit.AdminMailingTestSend).Int64("mailing_id", out.ID).Str("kind", text.Kind).Msg("mailing test sent")
	return out, nil
}

func (c *controller) Send(ctx context.Context, adminID, id int64) (entity.Mailing, error) {
	status, err := c.mail.Status(ctx, adminID)
	if err != nil {
		return entity.Mailing{}, err
	}
	if !status.SetUp {
		return entity.Mailing{}, &entity.MailingError{Message: _errNotSetUp}
	}
	m, err := c.repo.Start(ctx, id, adminID)
	switch {
	case errors.Is(err, mailings.ErrNotFound):
		return entity.Mailing{}, &entity.MailingError{Message: "Send yourself a test of this text first."}
	case errors.Is(err, mailings.ErrStarted):
		return entity.Mailing{}, &entity.MailingError{Message: "This email is being sent already."}
	case errors.Is(err, mailings.ErrNotReady):
		return entity.Mailing{}, &entity.MailingError{Message: c.newsLacks}
	case errors.Is(err, mailings.ErrNobody) && m.Kind == entity.MailingNews:
		if c.newsToAll {
			return entity.Mailing{}, &entity.MailingError{Message: "Everybody has said no to news."}
		}
		return entity.Mailing{}, &entity.MailingError{Message: "Nobody has said yes to news yet."}
	case errors.Is(err, mailings.ErrNobody):
		return entity.Mailing{}, &entity.MailingError{Message: "There is no account to send this to."}
	case err != nil:
		return entity.Mailing{}, err
	}
	out := mapper.FromMailingModelToEntity(m)
	out.Open = out.Recipients
	audit.SuccessFromContext(ctx, audit.AdminMailingSend).
		Int64("mailing_id", out.ID).Str("kind", out.Kind).Int64("recipients", out.Recipients).Msg("mailing started")
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return out, nil
}

func (c *controller) Stop(ctx context.Context, id int64) error {
	err := c.repo.Stop(ctx, id)
	if errors.Is(err, mailings.ErrNotFound) {
		return entity.ErrNotFound
	}
	if err != nil {
		return err
	}
	audit.SuccessFromContext(ctx, audit.AdminMailingStop).Int64("mailing_id", id).Msg("mailing stopped")
	return nil
}

func (c *controller) SetRate(ctx context.Context, perMinute int) error {
	if perMinute < 1 || perMinute > MaxPerMinute {
		return &entity.MailingError{Message: "Enter a number from 1 to 600."}
	}
	if err := c.repo.SetPerMinute(ctx, perMinute); err != nil {
		return err
	}
	audit.SuccessFromContext(ctx, audit.AdminMailingRateUpdate).Int("per_minute", perMinute).Msg("mailing rate set")
	return nil
}

// message is the email of mail to to, called name; news carries the
// unsubscribe link.
func (c *controller) message(to string, mail entity.MailingText, name, unsubscribe string) smtp.SendRequest {
	subject, text, html := render(mail.Subject, mail.Body, name, c.footer(unsubscribe))
	return smtp.SendRequest{To: []string{to}, Subject: subject, Body: text, HTML: html, Unsubscribe: unsubscribe}
}

func (c *controller) Unsubscribable(token string) bool {
	_, ok := security.NewsAccount(c.secret, token)
	return ok
}

func (c *controller) Unsubscribe(ctx context.Context, token string) error {
	userID, ok := security.NewsAccount(c.secret, token)
	if !ok {
		return entity.ErrNotFound
	}
	if err := c.repo.ChoseNews(ctx, userID, false, true); err != nil {
		return err
	}
	ended, err := c.repo.EndNews(ctx, userID)
	if err == nil && ended {
		audit.SuccessFromContext(ctx, audit.AccountSettingsUpdate).Str("user_id", monoflake.ID(userID).String()).
			Strs("groups", []string{entity.SettingsEmail}).Msg("unsubscribed from news by its link")
	}
	return err
}

// unwanted is whether a news email to userID is to be left out: asked as it
// goes out, so a no counts at once.
func (c *controller) unwanted(ctx context.Context, userID int64) (bool, error) {
	wants, err := c.repo.WantsNews(ctx, userID)
	if err != nil || !wants {
		return err == nil, err
	}
	return c.keptOut(ctx, userID), nil
}

func (c *controller) Run(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer recovery.Log("[mailing] the sender")
		for ctx.Err() == nil {
			wait := c.step(ctx)
			select {
			case <-ctx.Done():
			case <-c.wake:
			case <-time.After(wait):
			}
		}
	}()
	return done
}

// step sends the next email that is due, and is how long to wait before the
// one after. A panic of one leaves the loop running.
func (c *controller) step(ctx context.Context) (wait time.Duration) {
	wait = _idle
	defer recovery.Log("[mailing] sending")
	// An instance that cannot send leaves the rows and the pace to the others.
	if !c.setUp {
		return wait
	}
	end, ok := writepass.Begin(ctx)
	if !ok {
		return wait
	}
	defer end()
	if due, err := c.repo.Due(ctx, _unclearAfter); err != nil || !due {
		logFailed(err, "look for what is due")
		return wait
	}
	ok, next, err := c.repo.TakeSlot(ctx)
	if err != nil || !ok {
		logFailed(err, "take the next slot")
		if err == nil {
			// No longer than _idle: an admin may set a faster pace meanwhile.
			wait = min(next, _idle)
		}
		return wait
	}
	row, err := c.repo.Claim(ctx)
	claim := mapper.FromMailingClaimModelToEntity(row)
	if err != nil || claim == nil {
		logFailed(err, "claim an email")
		return wait
	}
	c.send(ctx, *claim)
	return 0
}

func logFailed(err error, what string) {
	if err != nil && !errors.Is(err, context.Canceled) {
		zlog.Error().Err(err).Msg("[mailing] failed to " + what)
	}
}

// send sends a claimed email and writes what became of it. A shutdown waits
// for it, as one cut off would be left unclear.
func (c *controller) send(ctx context.Context, claim entity.MailingClaim) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), _sendTimeout)
	defer cancel()
	held := mapper.FromMailingClaimEntityToModel(claim)
	finish := func(state entity.EmailState, delay time.Duration) {
		became := mapper.FromEmailStateEntityToModel(state)
		if err := c.repo.Finish(ctx, held, became, delay); err != nil {
			zlog.Error().Err(err).Int64("mailingID", claim.MailingID).Int64("userID", claim.UserID).
				Str("state", became).Msg("[mailing] failed to write what became of an email")
		}
	}

	address, fullName, err := c.repo.Recipient(ctx, claim.UserID)
	if errors.Is(err, mailings.ErrNotFound) {
		logFailed(c.repo.Drop(ctx, held), "drop a deleted account's email")
		return
	}
	var text entity.MailingText
	if err == nil {
		m, readErr := c.repo.Get(ctx, claim.MailingID)
		text, err = mapper.FromMailingModelToTextEntity(m), readErr
	}
	if err == nil && text.Kind == entity.MailingNews {
		var left bool
		if left, err = c.unwanted(ctx, claim.UserID); left {
			logFailed(c.repo.Drop(ctx, held), "drop an email nobody wants")
			return
		}
	}
	if err != nil {
		logFailed(err, "read an email")
		finish(entity.EmailOpen, _faultDelay)
		return
	}
	to, err := mail.ParseAddress(address)
	if err != nil {
		finish(entity.EmailFailed, 0)
		return
	}

	link := ""
	if text.Kind == entity.MailingNews {
		link = c.unsubscribeAt + security.NewsToken(c.secret, claim.UserID)
	}
	err = c.mail.Send(ctx, c.message(to.Address, text, firstName(fullName), link))
	if err == nil {
		finish(entity.EmailSent, 0)
		return
	}
	// The sender took the addresses out.
	zlog.Warn().Err(err).Int64("mailingID", claim.MailingID).Int64("userID", claim.UserID).Msg("[mailing] failed to send an email")
	// again tries it after the next of delays, and gives it up after the last.
	again := func(delays []time.Duration, count *int) {
		if *count < len(delays) {
			delay := delays[*count]
			*count++
			finish(entity.EmailOpen, delay)
			return
		}
		finish(entity.EmailFailed, 0)
	}
	switch smtp.OutcomeOf(err) {
	case smtp.NoServer:
		finish(entity.EmailOpen, _faultDelay)
		logFailed(c.repo.Pause(ctx, _faultPause), "pause")
	case smtp.Held:
		// Waited out for days, not for ever: the reply may be read wrongly.
		again(_heldDelays, &held.Held)
		logFailed(c.repo.Pause(ctx, _faultPause), "pause")
	case smtp.Dropped:
		// Counted, or one address that hangs the server is tried for ever;
		// paused, or a server that fails them all spends their tries fast.
		again(_laterDelays, &held.Tries)
		logFailed(c.repo.Pause(ctx, _faultPause), "pause")
	case smtp.Later:
		again(_laterDelays, &held.Tries)
	case smtp.Refused:
		finish(entity.EmailFailed, 0)
	default:
		finish(entity.EmailUnsure, 0)
	}
}
