// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package appadmin manages who may sign in to the admin pages besides the
// superadmin: the list of admins, and the one OIDC provider they sign in
// with. Being signed in by the provider is not enough: only an email on the
// list, not deleted, opens a session.
package appadmin

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/mustafaturan/monoflake"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	repo "github.com/agentrq/agentrq/backend/internal/repository/appadmins"
	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/idgen"
	"github.com/agentrq/agentrq/backend/internal/service/image"
	"github.com/agentrq/agentrq/backend/internal/service/security"
)

const (
	_defaultScopes = "openid email profile"
	_iconPrefix    = "data:image/png;base64,"
	// _iconSize is twice the 20 CSS pixels the sign-in button shows it at.
	_iconSize  = 40
	_maxIcon   = 2 << 20
	_maxEmail  = 254
	_maxField  = 2048
	_provider  = "admin-oidc"
	_discovery = 10 * time.Second
)

// Controller manages the admins and signs them in.
type Controller interface {
	List(ctx context.Context) ([]entity.AppAdmin, error)
	Create(ctx context.Context, rq entity.CreateAppAdminRequest) (*entity.AppAdmin, error)
	// Delete ends the admin's access at once, open sessions too.
	Delete(ctx context.Context, rq entity.DeleteAppAdminRequest) error
	// Active reports whether the session still holds: its admin is not
	// deleted, and the provider it came from is on and unchanged.
	Active(ctx context.Context, s entity.AdminSession) (bool, error)
	OIDC(ctx context.Context) (*entity.AdminOIDC, error)
	// UpdateOIDC replaces the provider, which takes effect at once: turned
	// off or replaced, the sessions it opened end. One that is on must answer
	// with its discovery document.
	UpdateOIDC(ctx context.Context, rq entity.UpdateAdminOIDCRequest) (*entity.AdminOIDC, error)
	// SignInURL is the provider's page a sign-in with state starts at, which
	// sends it back to callbackURL, or with "" to the server's own.
	SignInURL(ctx context.Context, state, callbackURL string) (string, error)
	// SignIn is the session of the active admin the provider signed in.
	SignIn(ctx context.Context, rq entity.AdminSignInRequest) (entity.AdminSession, error)
}

// Params are the controller's dependencies.
type Params struct {
	Repository repo.Repository
	IDs        idgen.Service
	Image      image.Service
	// Key encrypts the client secret: auth.secretsEncryptionKey, 32 bytes.
	Key string
	// OtherKey only opens what Key does not.
	OtherKey string
	// CallbackURL is where the provider sends a sign-in back to.
	CallbackURL string
}

type controller struct {
	repo        repo.Repository
	ids         idgen.Service
	image       image.Service
	key         string
	otherKey    string
	callbackURL string
	client      *http.Client
}

// New returns the controller.
func New(p Params) Controller {
	return &controller{repo: p.Repository, ids: p.IDs, image: p.Image, key: p.Key, otherKey: p.OtherKey, callbackURL: p.CallbackURL, client: &http.Client{Timeout: _discovery}}
}

func (c *controller) List(ctx context.Context) ([]entity.AppAdmin, error) {
	rows, err := c.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]entity.AppAdmin, len(rows))
	for i, r := range rows {
		out[i] = entity.AppAdmin(r)
	}
	return out, nil
}

func (c *controller) Create(ctx context.Context, rq entity.CreateAppAdminRequest) (*entity.AppAdmin, error) {
	email, ok := normalEmail(rq.Email)
	if !ok {
		return nil, &entity.AppAdminError{Message: "Enter a valid email address."}
	}
	admin := model.AppAdmin{ID: c.ids.NextID(), Email: email, CreatedAt: time.Now().UTC()}
	created, err := c.repo.Create(ctx, admin)
	if err != nil {
		return nil, err
	}
	if !created {
		return nil, &entity.AppAdminError{Message: "An admin with this email already exists.", Conflict: true}
	}
	audit.SuccessFromContext(ctx, audit.AdminUserCreate).Str("admin_id", monoflake.ID(admin.ID).String()).Msg("admin added")
	out := entity.AppAdmin(admin)
	return &out, nil
}

func (c *controller) Delete(ctx context.Context, rq entity.DeleteAppAdminRequest) error {
	id := monoflake.ID(rq.ID).String()
	deleted, err := c.repo.Delete(ctx, rq.ID, time.Now().UTC())
	if err != nil {
		return err
	}
	if !deleted {
		return entity.ErrNotFound
	}
	audit.SuccessFromContext(ctx, audit.AdminUserDelete).Str("admin_id", id).Msg("admin deleted")
	return nil
}

func (c *controller) Active(ctx context.Context, s entity.AdminSession) (bool, error) {
	return c.repo.Active(ctx, s.ID, s.SignInID)
}

func (c *controller) OIDC(ctx context.Context) (*entity.AdminOIDC, error) {
	row, err := c.repo.OIDC(ctx)
	if err != nil {
		return nil, err
	}
	return shown(row), nil
}

func (c *controller) UpdateOIDC(ctx context.Context, rq entity.UpdateAdminOIDCRequest) (*entity.AdminOIDC, error) {
	old, err := c.repo.OIDC(ctx)
	if err != nil {
		return nil, err
	}
	next := old
	next.Enabled = rq.Enabled
	next.Name, next.Issuer, next.ClientID = strings.TrimSpace(rq.Name), strings.TrimSpace(rq.Issuer), strings.TrimSpace(rq.ClientID)
	if next.Scopes = strings.Join(strings.Fields(rq.Scopes), " "); next.Scopes == "" {
		next.Scopes = _defaultScopes
	}
	for _, v := range []string{next.Name, next.Issuer, next.ClientID, rq.ClientSecret, next.Scopes} {
		if len(v) > _maxField {
			return nil, refused("A setting is longer than %d bytes.", _maxField)
		}
	}
	secret := strings.TrimSpace(rq.ClientSecret)
	if secret == "" && (next.Issuer != old.Issuer || next.ClientID != old.ClientID) {
		// The stored secret is the old provider's: never sent to another.
		next.ClientSecret, next.Nonce = "", ""
	}
	if secret != "" {
		if next.ClientSecret, next.Nonce, err = security.Encrypt(secret, c.key); err != nil {
			return nil, err
		}
	}
	if next.Icon, err = c.icon(ctx, rq.Icon, old.Icon); err != nil {
		return nil, err
	}
	if next.Enabled {
		if err := c.checkOIDC(ctx, &next); err != nil {
			return nil, err
		}
	}
	if next.Enabled != old.Enabled || next.Issuer != old.Issuer || next.ClientID != old.ClientID || next.ClientSecret != old.ClientSecret {
		next.SignInID = c.ids.NextID()
	}
	fields := changed(old, next)
	if secret == "" {
		next.ClientSecret, next.Nonce = c.resealed(next.ClientSecret, next.Nonce)
	}
	if err := c.repo.SaveOIDC(ctx, next); err != nil {
		return nil, err
	}
	audit.SuccessFromContext(ctx, audit.AdminOidcUpdate).Bool("enabled", next.Enabled).Strs("changed", fields).Msg("admin sign-in provider changed")
	return shown(next), nil
}

func (c *controller) keys() security.Keys {
	return security.Keys{Current: c.key, Other: c.otherKey}
}

// resealed is a secret the save keeps, encrypted with the current key: what
// was read may be under the other one, and writing it back would undo a
// change of key that ran in between. One neither key opens is kept as it is.
func (c *controller) resealed(secret, nonce string) (string, string) {
	if secret == "" {
		return secret, nonce
	}
	plain, err := c.keys().Decrypt(secret, nonce)
	if err != nil {
		return secret, nonce
	}
	next, fresh, err := c.keys().Encrypt(plain)
	if err != nil {
		return secret, nonce
	}
	return next, fresh
}

// checkOIDC refuses a provider nobody could sign in with, and fills in the
// endpoints its issuer names.
func (c *controller) checkOIDC(ctx context.Context, p *model.AppAdminOIDC) error {
	for _, f := range [][2]string{{"name", p.Name}, {"issuer URL", p.Issuer}, {"client ID", p.ClientID}, {"client secret", p.ClientSecret}} {
		if f[1] == "" {
			return refused("Enter the %s.", f[0])
		}
	}
	if scopes := strings.Fields(p.Scopes); !slices.Contains(scopes, "openid") || !slices.Contains(scopes, "email") {
		return refused("The scopes must include openid and email.")
	}
	at, err := auth.DiscoverOIDC(ctx, c.client, p.Issuer)
	if err != nil {
		return &entity.AppAdminError{Message: err.Error()}
	}
	p.AuthURL, p.TokenURL, p.UserInfoURL = at.AuthURL, at.TokenURL, at.UserInfoURL
	return nil
}

// icon is the icon to store for the data URL sent: the stored one when it was
// sent back unchanged, else a square PNG of the image.
func (c *controller) icon(ctx context.Context, sent, stored string) (string, error) {
	if sent == "" || sent == _iconPrefix+stored {
		return strings.TrimPrefix(sent, _iconPrefix), nil
	}
	_, b64, ok := strings.Cut(sent, ";base64,")
	raw, err := base64.StdEncoding.DecodeString(b64)
	if !ok || err != nil {
		return "", refused("The icon must be a PNG, JPEG, GIF or WebP image.")
	}
	if len(raw) > _maxIcon {
		return "", refused("The icon is larger than %d MB.", _maxIcon>>20)
	}
	pic, err := c.image.SquarePNG(ctx, raw, _iconSize)
	if err != nil {
		return "", refused("The icon must be a PNG, JPEG, GIF or WebP image, at most 4096 pixels a side.")
	}
	return base64.StdEncoding.EncodeToString(pic), nil
}

func (c *controller) SignInURL(ctx context.Context, state, callbackURL string) (string, error) {
	svc, _, err := c.provider(ctx)
	if err != nil {
		return "", err
	}
	return svc.GetAuthURL(state, callbackURL), nil
}

func (c *controller) SignIn(ctx context.Context, rq entity.AdminSignInRequest) (entity.AdminSession, error) {
	var none entity.AdminSession
	svc, signInID, err := c.provider(ctx)
	if err != nil {
		return none, err
	}
	user, err := svc.Exchange(ctx, rq.Code, rq.CallbackURL)
	if errors.Is(err, auth.ErrEmailNotVerified) {
		return none, entity.ErrAdminEmailUnverified
	}
	if err != nil {
		return none, err
	}
	email, ok := normalEmail(user.Email)
	if !ok {
		return none, entity.ErrAdminNotAllowed
	}
	id, err := c.repo.SignIn(writepass.WithAdmin(ctx), email, time.Now().UTC())
	if err != nil {
		return none, err
	}
	if id == 0 {
		return none, entity.ErrAdminNotAllowed
	}
	return entity.AdminSession{ID: id, SignInID: signInID}, nil
}

// provider signs in with the provider as it is stored now, so a change needs
// no restart, on any instance; with its SignInID.
func (c *controller) provider(ctx context.Context) (auth.Service, int64, error) {
	row, err := c.repo.OIDC(ctx)
	if err != nil {
		return nil, 0, err
	}
	if !row.Enabled {
		return nil, 0, entity.ErrAdminOIDCOff
	}
	secret, err := c.keys().Decrypt(row.ClientSecret, row.Nonce)
	if err != nil {
		return nil, 0, fmt.Errorf("admin OIDC client secret: %w", err)
	}
	return auth.NewOAuth2(auth.OAuth2Provider{
		ID: _provider, ClientID: row.ClientID, ClientSecret: secret, Scopes: strings.Fields(row.Scopes),
		AuthURL: row.AuthURL, TokenURL: row.TokenURL, UserInfoURL: row.UserInfoURL,
	}, c.callbackURL), row.SignInID, nil
}

// normalEmail is the address as it is stored and compared, in lower case. An
// address outside ASCII is refused: some of its letters turn into ASCII ones
// in lower case, and would match someone else's.
func normalEmail(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if len(raw) > _maxEmail || strings.ContainsFunc(raw, func(r rune) bool { return r > 126 || r <= ' ' }) {
		return "", false
	}
	addr, err := mail.ParseAddress(raw)
	if err != nil || addr.Address != raw {
		return "", false
	}
	return strings.ToLower(raw), true
}

func shown(row model.AppAdminOIDC) *entity.AdminOIDC {
	out := &entity.AdminOIDC{
		Enabled: row.Enabled, Name: row.Name, Issuer: row.Issuer, ClientID: row.ClientID,
		HasClientSecret: row.ClientSecret != "", Scopes: row.Scopes,
	}
	if out.Scopes == "" {
		out.Scopes = _defaultScopes
	}
	if row.Icon != "" {
		out.Icon = _iconPrefix + row.Icon
	}
	return out
}

// changed names the settings that differ, for the audit line: never a value.
func changed(old, next model.AppAdminOIDC) []string {
	out := []string{}
	for _, f := range []struct {
		name    string
		differs bool
	}{
		{"enabled", old.Enabled != next.Enabled},
		{"name", old.Name != next.Name},
		{"issuer", old.Issuer != next.Issuer},
		{"client_id", old.ClientID != next.ClientID},
		{"client_secret", old.ClientSecret != next.ClientSecret},
		{"scopes", old.Scopes != next.Scopes},
		{"icon", old.Icon != next.Icon},
	} {
		if f.differs {
			out = append(out, f.name)
		}
	}
	return out
}

func refused(format string, args ...any) error {
	return &entity.AppAdminError{Message: fmt.Sprintf(format, args...)}
}
