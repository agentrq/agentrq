// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package secret keeps an account's named secrets, for its hooks and later
// its connectors, and the single-use links by which an agent asks its human
// for one. A value goes in sealed and comes out only to what runs a hook:
// never to a person, an agent, a log or telemetry.
package secret

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const (
	// MaxSecrets is the most secrets an account may keep.
	MaxSecrets = 100
	// MaxValue is the longest value kept, in bytes: a hook input's cap.
	MaxValue = 4096
	// RequestPath is where a request's link opens, before its token.
	RequestPath = "/secrets/request/"
)

// NamePattern is what a secret's name must match.
var NamePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

// Controller manages an account's secrets.
type Controller interface {
	List(ctx context.Context, userID int64) ([]entity.Secret, error)
	Create(ctx context.Context, userID int64, name, value string) (entity.Secret, error)
	Rotate(ctx context.Context, userID, id int64, value string) (entity.Secret, error)
	Delete(ctx context.Context, userID, id int64) error
	// Exists reports whether the account keeps a secret of that name.
	Exists(ctx context.Context, userID int64, name string) (bool, error)
	// Values opens the account's secrets named in names, for a hook's run
	// only. A name it does not keep is left out of the result.
	Values(ctx context.Context, userID int64, names []string) (map[string]string, error)

	// Ask opens a request for a secret and returns the link to it, the only
	// place its token is.
	Ask(ctx context.Context, ask entity.SecretAsk) (string, error)
	// Request returns an open request of the account by its link's token;
	// a used, expired or another account's one is ErrNotFound.
	Request(ctx context.Context, userID int64, token string) (entity.SecretRequest, error)
	// Answer saves the value under the request's name, replacing the one
	// kept, and closes the request. Decline closes it without a value.
	Answer(ctx context.Context, userID int64, token, value string) (entity.SecretRequest, error)
	Decline(ctx context.Context, userID int64, token string) (entity.SecretRequest, error)
}

// Repository is what the controller reads and writes.
type Repository interface {
	ListSecrets(ctx context.Context, userID int64) ([]model.Secret, error)
	CountSecrets(ctx context.Context, userID int64) (int64, error)
	GetSecret(ctx context.Context, id, userID int64) (model.Secret, error)
	GetSecretByName(ctx context.Context, userID int64, name string) (model.Secret, error)
	ListSecretsByName(ctx context.Context, userID int64, names []string) ([]model.Secret, error)
	CreateSecret(ctx context.Context, s model.Secret) error
	SetSecretValue(ctx context.Context, id, userID int64, value string) error
	DeleteSecret(ctx context.Context, id, userID int64) error
	CreateSecretRequest(ctx context.Context, req model.SecretRequest) error
	GetSecretRequest(ctx context.Context, tokenHash string, userID int64, now time.Time) (model.SecretRequest, error)
	UseSecretRequest(ctx context.Context, id, userID int64, now time.Time) error
	ListHookRegistrations(ctx context.Context, userID int64) ([]model.HookRegistration, error)
}

// Publisher carries the controller's telemetry.
type Publisher interface {
	Publish(ctx context.Context, req pubsub.PublishRequest) (*pubsub.PublishResponse, error)
}

// Params are a controller's dependencies.
type Params struct {
	Repository Repository
	IDGen      idgen.Service
	PubSub     Publisher
	// TokenKey seals the values: 32 bytes.
	TokenKey string
	// BaseURL is the server's, which a request's link starts with.
	BaseURL string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

type controller struct {
	repo     Repository
	ids      idgen.Service
	pubsub   Publisher
	tokenKey string
	baseURL  string
	now      func() time.Time
}

// New returns a secrets controller.
func New(p Params) Controller {
	c := &controller{repo: p.Repository, ids: p.IDGen, pubsub: p.PubSub, tokenKey: p.TokenKey, baseURL: p.BaseURL, now: p.Now}
	if c.now == nil {
		c.now = time.Now
	}
	return c
}

func (c *controller) List(ctx context.Context, userID int64) ([]entity.Secret, error) {
	secrets, err := c.repo.ListSecrets(ctx, userID)
	if err != nil {
		return nil, err
	}
	uses, err := c.uses(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]entity.Secret, len(secrets))
	for i, s := range secrets {
		out[i] = toEntity(s, uses[s.Name])
	}
	return out, nil
}

func (c *controller) Create(ctx context.Context, userID int64, name, value string) (entity.Secret, error) {
	if !NamePattern.MatchString(name) {
		return entity.Secret{}, invalid("a name is capital letters, digits and _, starting with a letter, at most 64")
	}
	sealed, err := c.seal(userID, name, value)
	if err != nil {
		return entity.Secret{}, err
	}
	n, err := c.repo.CountSecrets(ctx, userID)
	if err != nil {
		return entity.Secret{}, err
	}
	if n >= MaxSecrets {
		return entity.Secret{}, &entity.SecretError{Kind: entity.SecretLimit,
			Message: fmt.Sprintf("you have %d secrets, the most an account may keep; delete one to add another", MaxSecrets)}
	}
	s := model.Secret{ID: c.ids.NextID(), UserID: userID, Name: name, Value: sealed}
	if err := c.repo.CreateSecret(ctx, s); errors.Is(err, base.ErrSecretExists) {
		return entity.Secret{}, &entity.SecretError{Kind: entity.SecretConflict,
			Message: fmt.Sprintf("there is already a secret %s; give it a new value instead", name)}
	} else if err != nil {
		return entity.Secret{}, err
	}
	c.emit(ctx, entity.ActionSecretCreate, userID, 0, s.ID)
	return c.get(ctx, userID, s.ID)
}

func (c *controller) Rotate(ctx context.Context, userID, id int64, value string) (entity.Secret, error) {
	if err := checkValue(value); err != nil {
		return entity.Secret{}, err
	}
	s, err := c.repo.GetSecret(ctx, id, userID)
	if err != nil {
		return entity.Secret{}, err
	}
	sealed, err := c.seal(userID, s.Name, value)
	if err != nil {
		return entity.Secret{}, err
	}
	if err := c.repo.SetSecretValue(ctx, id, userID, sealed); err != nil {
		return entity.Secret{}, err
	}
	c.emit(ctx, entity.ActionSecretRotate, userID, 0, id)
	return c.get(ctx, userID, id)
}

func (c *controller) Delete(ctx context.Context, userID, id int64) error {
	if err := c.repo.DeleteSecret(ctx, id, userID); err != nil {
		return err
	}
	c.emit(ctx, entity.ActionSecretDelete, userID, 0, id)
	return nil
}

func (c *controller) Exists(ctx context.Context, userID int64, name string) (bool, error) {
	_, err := c.repo.GetSecretByName(ctx, userID, name)
	if errors.Is(err, base.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

func (c *controller) Values(ctx context.Context, userID int64, names []string) (map[string]string, error) {
	secrets, err := c.repo.ListSecretsByName(ctx, userID, names)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(secrets))
	for _, s := range secrets {
		nonce, sealed, _ := strings.Cut(s.Value, ":")
		plain, err := security.DecryptAAD(sealed, c.tokenKey, nonce, aad(s.UserID, s.Name))
		if err != nil {
			return nil, fmt.Errorf("secret: open %d: %w", s.ID, err)
		}
		out[s.Name] = plain
	}
	return out, nil
}

func (c *controller) Ask(ctx context.Context, ask entity.SecretAsk) (string, error) {
	if !NamePattern.MatchString(ask.Name) {
		return "", invalid("secretName is capital letters, digits and _, starting with a letter, at most 64, such as PAGERDUTY_WEBHOOK_SECRET")
	}
	token := rand.Text()
	req := model.SecretRequest{
		ID: c.ids.NextID(), TokenHash: hashToken(token), UserID: ask.UserID, WorkspaceID: ask.WorkspaceID,
		TaskID: ask.TaskID, Name: ask.Name, Message: ask.Message, ElicitationID: ask.ElicitationID, ExpiresAt: ask.ExpiresAt,
	}
	if err := c.repo.CreateSecretRequest(ctx, req); err != nil {
		return "", err
	}
	c.emit(ctx, entity.ActionSecretRequest, ask.UserID, ask.WorkspaceID, req.ID)
	return c.baseURL + RequestPath + token, nil
}

func (c *controller) Request(ctx context.Context, userID int64, token string) (entity.SecretRequest, error) {
	req, err := c.repo.GetSecretRequest(ctx, hashToken(token), userID, c.now())
	if err != nil {
		return entity.SecretRequest{}, err
	}
	out := entity.SecretRequest{
		ID: req.ID, Name: req.Name, Message: req.Message, WorkspaceID: req.WorkspaceID, TaskID: req.TaskID,
		ElicitationID: req.ElicitationID, ExpiresAt: req.ExpiresAt, UsedBy: []entity.SecretUse{},
	}
	exists, err := c.Exists(ctx, userID, req.Name)
	if err != nil {
		return entity.SecretRequest{}, err
	}
	if exists {
		uses, err := c.uses(ctx, userID)
		if err != nil {
			return entity.SecretRequest{}, err
		}
		out.Exists = true
		out.UsedBy = orEmpty(uses[req.Name])
	}
	return out, nil
}

func (c *controller) Answer(ctx context.Context, userID int64, token, value string) (entity.SecretRequest, error) {
	if err := checkValue(value); err != nil {
		return entity.SecretRequest{}, err
	}
	req, err := c.Request(ctx, userID, token)
	if err != nil {
		return entity.SecretRequest{}, err
	}
	sealed, err := c.seal(userID, req.Name, value)
	if err != nil {
		return entity.SecretRequest{}, err
	}
	// Claimed first: of two answers at once, only one saves.
	if err := c.repo.UseSecretRequest(ctx, req.ID, userID, c.now()); err != nil {
		return entity.SecretRequest{}, err
	}
	if err := c.put(ctx, userID, req.Name, sealed); err != nil {
		return entity.SecretRequest{}, err
	}
	c.emit(ctx, entity.ActionSecretRequestSave, userID, req.WorkspaceID, req.ID)
	return req, nil
}

func (c *controller) Decline(ctx context.Context, userID int64, token string) (entity.SecretRequest, error) {
	req, err := c.Request(ctx, userID, token)
	if err != nil {
		return entity.SecretRequest{}, err
	}
	if err := c.repo.UseSecretRequest(ctx, req.ID, userID, c.now()); err != nil {
		return entity.SecretRequest{}, err
	}
	c.emit(ctx, entity.ActionSecretRequestDecline, userID, req.WorkspaceID, req.ID)
	return req, nil
}

// put keeps a sealed value under name: a new secret, or a new value of the
// one kept. A request's answer is not held to the cap on the count: the
// human asked for it and saw where it goes.
func (c *controller) put(ctx context.Context, userID int64, name, sealed string) error {
	s, err := c.repo.GetSecretByName(ctx, userID, name)
	if err == nil {
		return c.repo.SetSecretValue(ctx, s.ID, userID, sealed)
	}
	if !errors.Is(err, base.ErrNotFound) {
		return err
	}
	err = c.repo.CreateSecret(ctx, model.Secret{ID: c.ids.NextID(), UserID: userID, Name: name, Value: sealed})
	if !errors.Is(err, base.ErrSecretExists) {
		return err
	}
	// Added meanwhile, by another tab: this value is the newer.
	if s, err = c.repo.GetSecretByName(ctx, userID, name); err != nil {
		return err
	}
	return c.repo.SetSecretValue(ctx, s.ID, userID, sealed)
}

func (c *controller) get(ctx context.Context, userID, id int64) (entity.Secret, error) {
	s, err := c.repo.GetSecret(ctx, id, userID)
	if err != nil {
		return entity.Secret{}, err
	}
	uses, err := c.uses(ctx, userID)
	if err != nil {
		return entity.Secret{}, err
	}
	return toEntity(s, uses[s.Name]), nil
}

// uses maps each secret's name to what reads it: the account's hook
// registrations, by their inputs' references. Names are not secret, so this
// opens nothing.
func (c *controller) uses(ctx context.Context, userID int64) (map[string][]entity.SecretUse, error) {
	regs, err := c.repo.ListHookRegistrations(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := map[string][]entity.SecretUse{}
	for _, reg := range regs {
		for _, name := range RefNames(reg.SecretRefs) {
			out[name] = append(out[name], entity.SecretUse{Kind: entity.SecretUseHookRegistration, ID: reg.ID, Name: reg.Name})
		}
	}
	return out, nil
}

// RefNames returns the distinct secret names a registration's references,
// {input: name} as JSON, point at, sorted.
func RefNames(refs string) []string {
	var byInput map[string]string
	_ = json.Unmarshal([]byte(refs), &byInput) // written by the hook controller
	var names []string
	for _, name := range byInput {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// seal encrypts a value bound to its owner and name, so a sealed value
// copied to another account's row, or another name, does not open.
func (c *controller) seal(userID int64, name, value string) (string, error) {
	if err := checkValue(value); err != nil {
		return "", err
	}
	sealed, nonce, err := security.EncryptAAD(value, c.tokenKey, aad(userID, name))
	if err != nil {
		return "", fmt.Errorf("secret: seal: %w", err)
	}
	return nonce + ":" + sealed, nil
}

func checkValue(value string) error {
	if value == "" || len(value) > MaxValue {
		return invalid("a value of 1 to %d bytes is required", MaxValue)
	}
	return nil
}

// aad is the additional data a secret's value is sealed with: its owner and
// its name.
func aad(userID int64, name string) []byte {
	return fmt.Appendf(nil, "agentrq/secret/v1\x00%d\x00%s", userID, name)
}

// emit sends a secret's telemetry, never its value; nil PubSub sends none.
func (c *controller) emit(ctx context.Context, action entity.Action, userID, workspaceID, resourceID int64) {
	if c.pubsub == nil {
		return
	}
	origin := entity.GetOrigin(ctx)
	if origin == entity.OriginInvalid {
		origin = entity.OriginAPI
	}
	actor := entity.ActorHuman
	if action == entity.ActionSecretRequest {
		actor = entity.ActorAgent
	}
	_, _ = c.pubsub.Publish(ctx, pubsub.PublishRequest{PubSubID: entity.PubSubTopicCRUD, Event: entity.CRUDEvent{
		Action: action, UserID: userID, WorkspaceID: workspaceID, ResourceType: entity.ResourceSecret,
		ResourceID: resourceID, Actor: actor, Origin: origin,
	}})
}

func toEntity(s model.Secret, uses []entity.SecretUse) entity.Secret {
	return entity.Secret{ID: s.ID, Name: s.Name, UsedBy: orEmpty(uses), CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt}
}

func orEmpty(uses []entity.SecretUse) []entity.SecretUse {
	if uses == nil {
		return []entity.SecretUse{}
	}
	return uses
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func invalid(format string, a ...any) error {
	return &entity.SecretError{Kind: entity.SecretInvalid, Message: fmt.Sprintf(format, a...)}
}
