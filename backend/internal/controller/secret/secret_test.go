// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package secret

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
)

const key = "0123456789abcdef0123456789abcdef"

var errDB = errors.New("db down")

// fakeRepo keeps rows in maps; each err field fails its method.
type fakeRepo struct {
	secrets  map[int64]model.Secret
	requests map[int64]model.SecretRequest
	regs     []model.HookRegistration

	listErr, countErr, getErr, byNameErr, listByNameErr, createErr, setErr, deleteErr error
	createReqErr, getReqErr, useErr, answerErr, regsErr                               error
}

func newRepo() *fakeRepo {
	return &fakeRepo{secrets: map[int64]model.Secret{}, requests: map[int64]model.SecretRequest{}}
}

func (r *fakeRepo) ListSecrets(_ context.Context, userID int64) ([]model.Secret, error) {
	var out []model.Secret
	for _, s := range r.secrets {
		if s.UserID == userID {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b model.Secret) int { return strings.Compare(a.Name, b.Name) })
	return out, r.listErr
}

func (r *fakeRepo) CountSecrets(ctx context.Context, userID int64) (int64, error) {
	s, _ := r.ListSecrets(ctx, userID)
	return int64(len(s)), r.countErr
}

func (r *fakeRepo) GetSecret(_ context.Context, id, userID int64) (model.Secret, error) {
	if r.getErr != nil {
		return model.Secret{}, r.getErr
	}
	s, ok := r.secrets[id]
	if !ok || s.UserID != userID {
		return model.Secret{}, base.ErrNotFound
	}
	return s, nil
}

func (r *fakeRepo) GetSecretByName(_ context.Context, userID int64, name string) (model.Secret, error) {
	if r.byNameErr != nil {
		return model.Secret{}, r.byNameErr
	}
	for _, s := range r.secrets {
		if s.UserID == userID && s.Name == name {
			return s, nil
		}
	}
	return model.Secret{}, base.ErrNotFound
}

func (r *fakeRepo) ListSecretsByName(_ context.Context, userID int64, names []string) ([]model.Secret, error) {
	var out []model.Secret
	for _, s := range r.secrets {
		if s.UserID == userID && slices.Contains(names, s.Name) {
			out = append(out, s)
		}
	}
	return out, r.listByNameErr
}

func (r *fakeRepo) CreateSecret(ctx context.Context, s model.Secret) error {
	if r.createErr != nil {
		return r.createErr
	}
	if _, err := r.GetSecretByName(ctx, s.UserID, s.Name); err == nil {
		return base.ErrSecretExists
	}
	r.secrets[s.ID] = s
	return nil
}

func (r *fakeRepo) SetSecretValue(_ context.Context, id, userID int64, value string) error {
	if r.setErr != nil {
		return r.setErr
	}
	s, ok := r.secrets[id]
	if !ok || s.UserID != userID {
		return base.ErrNotFound
	}
	s.Value = value
	r.secrets[id] = s
	return nil
}

func (r *fakeRepo) DeleteSecret(_ context.Context, id, userID int64) error {
	if r.deleteErr != nil {
		return r.deleteErr
	}
	s, ok := r.secrets[id]
	if !ok || s.UserID != userID {
		return base.ErrNotFound
	}
	delete(r.secrets, id)
	return nil
}

func (r *fakeRepo) CreateSecretRequest(_ context.Context, req model.SecretRequest) error {
	if r.createReqErr != nil {
		return r.createReqErr
	}
	r.requests[req.ID] = req
	return nil
}

func (r *fakeRepo) GetSecretRequest(_ context.Context, hash string, userID int64, now time.Time) (model.SecretRequest, error) {
	if r.getReqErr != nil {
		return model.SecretRequest{}, r.getReqErr
	}
	for _, q := range r.requests {
		if q.TokenHash == hash && q.UserID == userID && q.UsedAt == nil && q.ExpiresAt.After(now) {
			return q, nil
		}
	}
	return model.SecretRequest{}, base.ErrNotFound
}

func (r *fakeRepo) UseSecretRequest(_ context.Context, id, userID int64, now time.Time) error {
	if r.useErr != nil {
		return r.useErr
	}
	q, ok := r.requests[id]
	if !ok || q.UserID != userID || q.UsedAt != nil {
		return base.ErrNotFound
	}
	q.UsedAt = &now
	r.requests[id] = q
	return nil
}

// AnswerSecretRequest is all or nothing, as the repository's transaction:
// answerErr fails it with the request left open.
func (r *fakeRepo) AnswerSecretRequest(_ context.Context, id int64, now time.Time, s model.Secret) error {
	if r.answerErr != nil {
		return r.answerErr
	}
	q, ok := r.requests[id]
	if !ok || q.UserID != s.UserID || q.UsedAt != nil || !q.ExpiresAt.After(now) {
		return base.ErrNotFound
	}
	q.UsedAt = &now
	r.requests[id] = q
	for kid, kept := range r.secrets {
		if kept.UserID == s.UserID && kept.Name == s.Name {
			kept.Value = s.Value
			r.secrets[kid] = kept
			return nil
		}
	}
	r.secrets[s.ID] = s
	return nil
}

func (r *fakeRepo) ListHookRegistrations(_ context.Context, userID int64) ([]model.HookRegistration, error) {
	var out []model.HookRegistration
	for _, reg := range r.regs {
		if reg.UserID == userID {
			out = append(out, reg)
		}
	}
	return out, r.regsErr
}

type ids struct{ n int64 }

func (i *ids) NextID() int64 { i.n++; return i.n }

type events struct{ got []entity.CRUDEvent }

func (e *events) Publish(_ context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error) {
	e.got = append(e.got, req.Event.(entity.CRUDEvent))
	return nil, nil
}

func (e *events) actions() []string {
	var out []string
	for _, ev := range e.got {
		out = append(out, ev.Action.String())
	}
	return out
}

var now = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func newController(repo *fakeRepo) (Controller, *events) {
	ev := &events{}
	return New(Params{Repository: repo, IDGen: &ids{}, PubSub: ev, TokenKey: key, BaseURL: "https://rq",
		Now: func() time.Time { return now }}), ev
}

func kind(err error) entity.SecretErrorKind {
	var se *entity.SecretError
	if errors.As(err, &se) {
		return se.Kind
	}
	return 0
}

func TestCreate_SealsTheValueAndListsWhatUsesIt(t *testing.T) {
	repo := newRepo()
	repo.regs = []model.HookRegistration{
		{ID: 50, UserID: 1, Name: "PagerDuty prod", SecretRefs: `{"secret":"PD_SECRET","other":"PD_SECRET"}`},
		{ID: 51, UserID: 1, Name: "Vercel", SecretRefs: `{}`},
		{ID: 52, UserID: 2, Name: "Not mine", SecretRefs: `{"secret":"PD_SECRET"}`},
	}
	c, ev := newController(repo)
	ctx := context.Background()

	s, err := c.Create(ctx, 1, "PD_SECRET", "s3cr3t")
	if err != nil {
		t.Fatalf("Create = %v", err)
	}
	if s.Name != "PD_SECRET" || len(s.UsedBy) != 1 || s.UsedBy[0] != (entity.SecretUse{Kind: entity.SecretUseHookRegistration, ID: 50, Name: "PagerDuty prod"}) {
		t.Fatalf("Create = %+v, want PD_SECRET used by PagerDuty prod once", s)
	}
	stored := repo.secrets[s.ID].Value
	if strings.Contains(stored, "s3cr3t") || !strings.Contains(stored, ":") {
		t.Fatalf("stored value %q is not sealed", stored)
	}
	if _, err := c.Create(ctx, 1, "UNUSED", "v"); err != nil {
		t.Fatalf("Create(UNUSED) = %v", err)
	}
	list, err := c.List(ctx, 1)
	if err != nil || len(list) != 2 || list[0].Name != "PD_SECRET" || list[1].Name != "UNUSED" || list[1].UsedBy == nil || len(list[1].UsedBy) != 0 {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if got := ev.actions(); !slices.Equal(got, []string{"secret_create", "secret_create"}) {
		t.Fatalf("telemetry = %v", got)
	}
	if ev.got[0].ResourceType != entity.ResourceSecret || ev.got[0].Origin != entity.OriginAPI || ev.got[0].Actor != entity.ActorHuman {
		t.Fatalf("event = %+v", ev.got[0])
	}

	values, err := c.Values(ctx, 1, []string{"PD_SECRET", "MISSING"})
	if err != nil || len(values) != 1 || values["PD_SECRET"] != "s3cr3t" {
		t.Fatalf("Values = %v, %v", values, err)
	}
	if ok, err := c.Exists(ctx, 1, "PD_SECRET"); !ok || err != nil {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
	if ok, err := c.Exists(ctx, 2, "PD_SECRET"); ok || err != nil {
		t.Fatalf("Exists for another account = %v, %v", ok, err)
	}
}

func TestCreate_Refusals(t *testing.T) {
	ctx := context.Background()
	repo := newRepo()
	c, _ := newController(repo)
	for _, tc := range []struct{ name, value string }{
		{"lower", "v"}, {"1START", "v"}, {"", "v"}, {strings.Repeat("A", 65), "v"},
		{"OK", ""}, {"OK", strings.Repeat("x", MaxValue+1)},
	} {
		if _, err := c.Create(ctx, 1, tc.name, tc.value); kind(err) != entity.SecretInvalid {
			t.Errorf("Create(%q, %d bytes) = %v, want refused as invalid", tc.name, len(tc.value), err)
		}
	}
	if _, err := c.Create(ctx, 1, "DUP", "v"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Create(ctx, 1, "DUP", "v"); kind(err) != entity.SecretConflict || !strings.Contains(err.Error(), "DUP") {
		t.Fatalf("a second DUP = %v, want a conflict naming it", err)
	}
	for i := len(repo.secrets); i < MaxSecrets; i++ {
		repo.secrets[int64(1000+i)] = model.Secret{ID: int64(1000 + i), UserID: 1, Name: "S" + strings.Repeat("A", i%60) + string(rune('A'+i%26))}
	}
	if _, err := c.Create(ctx, 1, "ONE_MORE", "v"); kind(err) != entity.SecretLimit || !strings.Contains(err.Error(), "100 secrets") {
		t.Fatalf("past the cap = %v, want the limit", err)
	}
}

func TestCreate_Failures(t *testing.T) {
	ctx := context.Background()
	for name, set := range map[string]func(*fakeRepo){
		"count":  func(r *fakeRepo) { r.countErr = errDB },
		"create": func(r *fakeRepo) { r.createErr = errDB },
		"get":    func(r *fakeRepo) { r.getErr = errDB },
		"uses":   func(r *fakeRepo) { r.regsErr = errDB },
	} {
		repo := newRepo()
		set(repo)
		c, _ := newController(repo)
		if _, err := c.Create(ctx, 1, "KEY", "v"); !errors.Is(err, errDB) {
			t.Errorf("%s failing: Create = %v, want it", name, err)
		}
	}
	c := New(Params{Repository: newRepo(), IDGen: &ids{}, TokenKey: "short"})
	if _, err := c.Create(ctx, 1, "KEY", "v"); err == nil || kind(err) != 0 {
		t.Fatalf("a bad key = %v, want a plain error", err)
	}
}

func TestList_Failures(t *testing.T) {
	for name, set := range map[string]func(*fakeRepo){
		"list": func(r *fakeRepo) { r.listErr = errDB },
		"uses": func(r *fakeRepo) { r.regsErr = errDB },
	} {
		repo := newRepo()
		set(repo)
		c, _ := newController(repo)
		if _, err := c.List(context.Background(), 1); !errors.Is(err, errDB) {
			t.Errorf("%s failing: List = %v", name, err)
		}
	}
}

func TestRotateAndDelete(t *testing.T) {
	ctx := context.Background()
	repo := newRepo()
	c, ev := newController(repo)
	s, _ := c.Create(ctx, 1, "KEY", "old")
	if _, err := c.Rotate(ctx, 1, s.ID, "new"); err != nil {
		t.Fatalf("Rotate = %v", err)
	}
	if v, _ := c.Values(ctx, 1, []string{"KEY"}); v["KEY"] != "new" {
		t.Fatalf("value after rotate = %q", v["KEY"])
	}
	if _, err := c.Rotate(ctx, 2, s.ID, "x"); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("rotating another account's = %v", err)
	}
	if _, err := c.Rotate(ctx, 1, s.ID, ""); kind(err) != entity.SecretInvalid {
		t.Fatalf("an empty value = %v", err)
	}
	if err := c.Delete(ctx, 2, s.ID); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("deleting another account's = %v", err)
	}
	if err := c.Delete(ctx, 1, s.ID); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if got := ev.actions(); !slices.Equal(got, []string{"secret_create", "secret_rotate", "secret_delete"}) {
		t.Fatalf("telemetry = %v", got)
	}
}

func TestValues_Failures(t *testing.T) {
	ctx := context.Background()
	repo := newRepo()
	repo.listByNameErr = errDB
	c, _ := newController(repo)
	if _, err := c.Values(ctx, 1, []string{"KEY"}); !errors.Is(err, errDB) {
		t.Fatalf("Values = %v", err)
	}
	repo = newRepo()
	repo.secrets[1] = model.Secret{ID: 1, UserID: 1, Name: "KEY", Value: "zz:zz"}
	c, _ = newController(repo)
	if _, err := c.Values(ctx, 1, []string{"KEY"}); err == nil {
		t.Fatal("a value that does not open read without an error")
	}
	repo.byNameErr = errDB
	if _, err := c.Exists(ctx, 1, "KEY"); !errors.Is(err, errDB) {
		t.Fatalf("Exists = %v", err)
	}
}

func ask(c Controller, t *testing.T) string {
	t.Helper()
	link, err := c.Ask(context.Background(), entity.SecretAsk{UserID: 1, WorkspaceID: 7, TaskID: 8, Name: "PD_SECRET",
		Message: "For the PagerDuty hook", ElicitationID: "q1", ExpiresAt: now.Add(15 * time.Minute)})
	if err != nil {
		t.Fatalf("Ask = %v", err)
	}
	if !strings.HasPrefix(link, "https://rq"+RequestPath) {
		t.Fatalf("link = %q", link)
	}
	return strings.TrimPrefix(link, "https://rq"+RequestPath)
}

func TestAsk_TheLinkIsTheOnlyPlaceItsTokenIs(t *testing.T) {
	repo := newRepo()
	c, ev := newController(repo)
	token := ask(c, t)
	if len(token) < 26 {
		t.Fatalf("token %q is too short to be unguessable", token)
	}
	for _, q := range repo.requests {
		if q.TokenHash == token || q.TokenHash != hashToken(token) || q.WorkspaceID != 7 || q.ElicitationID != "q1" {
			t.Fatalf("stored request = %+v", q)
		}
	}
	if ev.got[0].Action != entity.ActionSecretRequest || ev.got[0].Actor != entity.ActorAgent || ev.got[0].WorkspaceID != 7 {
		t.Fatalf("event = %+v", ev.got[0])
	}
	if _, err := c.Ask(context.Background(), entity.SecretAsk{Name: "bad name"}); kind(err) != entity.SecretInvalid || !strings.Contains(err.Error(), "secretName") {
		t.Fatalf("a bad name = %v", err)
	}
	repo.createReqErr = errDB
	if _, err := c.Ask(context.Background(), entity.SecretAsk{Name: "OK"}); !errors.Is(err, errDB) {
		t.Fatalf("a failed insert = %v", err)
	}
}

func TestRequest_ReadsAsGoneForAnyoneElseOrOnceUsed(t *testing.T) {
	ctx := context.Background()
	repo := newRepo()
	repo.regs = []model.HookRegistration{{ID: 50, UserID: 1, Name: "PagerDuty prod", SecretRefs: `{"secret":"PD_SECRET"}`}}
	c, ev := newController(repo)
	token := ask(c, t)

	got, err := c.Request(ctx, 1, token)
	if err != nil || got.Name != "PD_SECRET" || got.Exists || got.UsedBy == nil || got.Message != "For the PagerDuty hook" {
		t.Fatalf("Request = %+v, %v", got, err)
	}
	if _, err := c.Request(ctx, 2, token); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("another account = %v", err)
	}
	if _, err := c.Answer(ctx, 1, token, ""); kind(err) != entity.SecretInvalid {
		t.Fatalf("an empty answer = %v", err)
	}

	answered, err := c.Answer(ctx, 1, token, "v1")
	if err != nil || answered.ElicitationID != "q1" || answered.WorkspaceID != 7 {
		t.Fatalf("Answer = %+v, %v", answered, err)
	}
	if v, _ := c.Values(ctx, 1, []string{"PD_SECRET"}); v["PD_SECRET"] != "v1" {
		t.Fatalf("saved value = %q", v["PD_SECRET"])
	}
	if _, err := c.Answer(ctx, 1, token, "v2"); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("a second answer = %v, want gone", err)
	}

	// A second request for a name already kept shows what uses it, and
	// answering replaces the value.
	token = ask(c, t)
	got, err = c.Request(ctx, 1, token)
	if err != nil || !got.Exists || len(got.UsedBy) != 1 || got.UsedBy[0].Name != "PagerDuty prod" {
		t.Fatalf("Request of a kept name = %+v, %v", got, err)
	}
	if _, err := c.Answer(ctx, 1, token, "v2"); err != nil {
		t.Fatal(err)
	}
	if v, _ := c.Values(ctx, 1, []string{"PD_SECRET"}); v["PD_SECRET"] != "v2" {
		t.Fatalf("replaced value = %q", v["PD_SECRET"])
	}
	if n, _ := repo.CountSecrets(ctx, 1); n != 1 {
		t.Fatalf("%d secrets, want the one replaced", n)
	}

	token = ask(c, t)
	if _, err := c.Decline(ctx, 1, token); err != nil {
		t.Fatalf("Decline = %v", err)
	}
	if _, err := c.Decline(ctx, 1, token); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("a second decline = %v", err)
	}
	if got := ev.actions(); !slices.Equal(got, []string{"secret_request", "secret_request_save", "secret_request", "secret_request_save", "secret_request", "secret_request_decline"}) {
		t.Fatalf("telemetry = %v", got)
	}
}

func TestAnswer_AFailedSaveLeavesTheLinkOpen(t *testing.T) {
	ctx := context.Background()
	repo := newRepo()
	c, _ := newController(repo)
	token := ask(c, t)
	repo.answerErr = errDB
	if _, err := c.Answer(ctx, 1, token, "mine"); !errors.Is(err, errDB) {
		t.Fatalf("Answer = %v", err)
	}
	repo.answerErr = nil
	if _, err := c.Answer(ctx, 1, token, "mine"); err != nil {
		t.Fatalf("Answer, again = %v", err)
	}
	if v, _ := c.Values(ctx, 1, []string{"PD_SECRET"}); v["PD_SECRET"] != "mine" {
		t.Fatalf("value = %q", v["PD_SECRET"])
	}
	if _, err := c.Answer(ctx, 1, token, "again"); !errors.Is(err, base.ErrNotFound) {
		t.Fatalf("a third answer = %v, want ErrNotFound", err)
	}
}

func TestAnswerAndDecline_Failures(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		set     func(*fakeRepo)
		decline bool
	}{
		"read request": {set: func(r *fakeRepo) { r.getReqErr = errDB }},
		"uses":         {set: func(r *fakeRepo) { r.regsErr = errDB; r.secrets[5] = model.Secret{ID: 5, UserID: 1, Name: "PD_SECRET"} }},
		"exists":       {set: func(r *fakeRepo) { r.byNameErr = errDB }},
		"save":         {set: func(r *fakeRepo) { r.answerErr = errDB }},
		"decline read": {set: func(r *fakeRepo) { r.getReqErr = errDB }, decline: true},
		"decline use":  {set: func(r *fakeRepo) { r.useErr = errDB }, decline: true},
	} {
		repo := newRepo()
		c, _ := newController(repo)
		token := ask(c, t)
		tc.set(repo)
		var err error
		if tc.decline {
			_, err = c.Decline(ctx, 1, token)
		} else {
			_, err = c.Answer(ctx, 1, token, "v")
		}
		if !errors.Is(err, errDB) {
			t.Errorf("%s failing: %v, want it", name, err)
		}
	}
}

func TestNoPublisherSendsNothing(t *testing.T) {
	c := New(Params{Repository: newRepo(), IDGen: &ids{}, TokenKey: key})
	if _, err := c.Create(entity.WithOrigin(context.Background(), entity.OriginMCP), 1, "KEY", "v"); err != nil {
		t.Fatal(err)
	}
}

func TestRefNames(t *testing.T) {
	if got := RefNames(`{"b":"Y","a":"X","c":"X"}`); !slices.Equal(got, []string{"X", "Y"}) {
		t.Fatalf("RefNames = %v", got)
	}
	if got := RefNames(""); len(got) != 0 {
		t.Fatalf("RefNames of nothing = %v", got)
	}
}

func TestValues_ASealedValueOpensOnlyForItsOwnerAndName(t *testing.T) {
	ctx := context.Background()
	repo := newRepo()
	c, _ := newController(repo)
	mine, _ := c.Create(ctx, 1, "KEY", "mine")
	theirs, _ := c.Create(ctx, 2, "OTHER", "theirs")
	// A row of account 2, and a row of account 1 under another name, given
	// account 1's KEY's sealed value: neither opens.
	for _, target := range []model.Secret{repo.secrets[theirs.ID], {ID: 50, UserID: 1, Name: "ELSE"}} {
		target.Value = repo.secrets[mine.ID].Value
		repo.secrets[target.ID] = target
		if _, err := c.Values(ctx, target.UserID, []string{target.Name}); err == nil {
			t.Fatalf("account 1's KEY opened as account %d's %s", target.UserID, target.Name)
		}
	}
	if v, err := c.Values(ctx, 1, []string{"KEY"}); err != nil || v["KEY"] != "mine" {
		t.Fatalf("its own row = %v, %v", v, err)
	}
}

func TestRotate_AnUnreadableSecretIsNotSealed(t *testing.T) {
	repo := newRepo()
	c, _ := newController(repo)
	s, _ := c.Create(context.Background(), 1, "KEY", "old")
	repo.getErr = errDB
	if _, err := c.Rotate(context.Background(), 1, s.ID, "new"); !errors.Is(err, errDB) {
		t.Fatalf("Rotate = %v", err)
	}
	repo.getErr, repo.setErr = nil, errDB
	if _, err := c.Rotate(context.Background(), 1, s.ID, "new"); !errors.Is(err, errDB) {
		t.Fatalf("Rotate, its save failing = %v", err)
	}
}

func TestRotateAndAnswer_ASealThatFails(t *testing.T) {
	ctx := context.Background()
	repo := newRepo()
	c, _ := newController(repo)
	s, _ := c.Create(ctx, 1, "KEY", "old")
	token := ask(c, t)
	bad := New(Params{Repository: repo, IDGen: &ids{n: 100}, TokenKey: "short", BaseURL: "https://rq", Now: func() time.Time { return now }})
	if _, err := bad.Rotate(ctx, 1, s.ID, "new"); err == nil || kind(err) != 0 {
		t.Fatalf("Rotate with a bad key = %v", err)
	}
	if _, err := bad.Answer(ctx, 1, token, "new"); err == nil || kind(err) != 0 {
		t.Fatalf("Answer with a bad key = %v", err)
	}
	if _, err := c.Request(ctx, 1, token); err != nil {
		t.Fatalf("the request after a failed seal = %v, want it open", err)
	}
}
