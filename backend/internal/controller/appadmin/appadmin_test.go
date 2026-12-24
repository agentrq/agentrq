// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package appadmin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	stdimage "image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/mustafaturan/monoflake"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	repo "github.com/agentrq/agentrq/backend/internal/repository/appadmins"
	"github.com/agentrq/agentrq/backend/internal/service/image"
)

const testKey = "0123456789abcdef0123456789abcdef"

type gormConn struct{ db *gorm.DB }

func (c gormConn) Conn(context.Context) *gorm.DB { return c.db }
func (c gormConn) Close(context.Context)         {}

type counter struct{ n int64 }

func (c *counter) NextID() int64 { c.n++; return c.n }

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "admins.db")), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s, err := db.DB(); err == nil {
			_ = s.Close()
		}
	})
	if err := db.AutoMigrate(&model.AppAdmin{}, &model.AppAdminOIDC{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func newController(t *testing.T) (Controller, *gorm.DB) {
	db := newDB(t)
	return New(Params{Repository: repo.New(gormConn{db}), IDs: &counter{n: 1000}, Image: image.New(), Key: testKey, CallbackURL: "https://app.example/auth/admin/oidc/callback"}), db
}

// asSuperAdmin is a context whose audit lines are the superadmin's.
func asSuperAdmin() context.Context {
	return audit.ContextWithClient(context.Background(), audit.Client{Actor: audit.ActorSuperAdmin, RequestSource: audit.RequestSourceAPI, UserID: monoflake.ID(entity.SuperAdminID).String()})
}

func captureLog(t *testing.T) *bytes.Buffer {
	old := log.Logger
	t.Cleanup(func() { log.Logger = old })
	buf := &bytes.Buffer{}
	log.Logger = zerolog.New(buf)
	return buf
}

// provider is an OIDC provider whose userinfo answers info.
type provider struct {
	*httptest.Server
	info   map[string]any
	secret string
}

func newProvider(t *testing.T) *provider {
	p := &provider{}
	mux := http.NewServeMux()
	p.Server = httptest.NewServer(mux)
	t.Cleanup(p.Close)
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"issuer": p.URL, "authorization_endpoint": p.URL + "/authorize", "token_endpoint": p.URL + "/token", "userinfo_endpoint": p.URL + "/userinfo"})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		_, secret, _ := r.BasicAuth()
		if secret == "" {
			secret = r.Form.Get("client_secret")
		}
		p.secret = secret
		if r.Form.Get("code") != "good" {
			http.Error(w, "bad code", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"at","token_type":"Bearer"}`))
	})
	mux.HandleFunc("/userinfo", func(w http.ResponseWriter, _ *http.Request) { _ = json.NewEncoder(w).Encode(p.info) })
	return p
}

func (p *provider) config() entity.UpdateAdminOIDCRequest {
	return entity.UpdateAdminOIDCRequest{Enabled: true, Name: " Okta ", Issuer: p.URL, ClientID: "cid", ClientSecret: "s3cret-value"}
}

func pngURL(t *testing.T, side int) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, stdimage.NewRGBA(stdimage.Rect(0, 0, side, side))); err != nil {
		t.Fatal(err)
	}
	return _iconPrefix + base64.StdEncoding.EncodeToString(buf.Bytes())
}

func TestAddingAndDeletingAnAdmin(t *testing.T) {
	c, _ := newController(t)
	ctx, buf := asSuperAdmin(), captureLog(t)

	admin, err := c.Create(ctx, entity.CreateAppAdminRequest{Email: " Ada@Example.com "})
	if err != nil || admin.Email != "ada@example.com" || admin.ID != 1001 || admin.CreatedAt.IsZero() || admin.LastSignedInAt != nil || admin.DeletedAt != nil {
		t.Fatalf("created %+v, %v", admin, err)
	}
	id := monoflake.ID(admin.ID).String()
	line := `"action":"admin.user.create","outcome":"success","actor":"superadmin","request_source":"api","user_id":"00000000001","admin_id":"` + id + `"`
	if !strings.Contains(buf.String(), line) {
		t.Errorf("audited %s, want %s", buf, line)
	}

	var refused *entity.AppAdminError
	if _, err := c.Create(ctx, entity.CreateAppAdminRequest{Email: "ADA@example.com"}); !errors.As(err, &refused) || !refused.Conflict {
		t.Errorf("the same email again: err = %v, want a conflict", err)
	}

	buf.Reset()
	if err := c.Delete(ctx, entity.DeleteAppAdminRequest{ID: admin.ID}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"action":"admin.user.delete"`) || !strings.Contains(buf.String(), `"admin_id":"`+id+`"`) || strings.Contains(buf.String(), "example.com") {
		t.Errorf("audited %s", buf)
	}
	if ok, _ := c.Active(ctx, entity.AdminSession{ID: admin.ID}); ok {
		t.Error("a deleted admin is active")
	}
	list, err := c.List(ctx)
	if err != nil || len(list) != 1 || list[0].Email != "deleted_"+id+"_ada@example.com" || list[0].DeletedAt == nil {
		t.Errorf("list = %+v, %v", list, err)
	}
	buf.Reset()
	if err := c.Delete(ctx, entity.DeleteAppAdminRequest{ID: admin.ID}); !errors.Is(err, entity.ErrNotFound) || buf.Len() != 0 {
		t.Errorf("a second delete = %v, audited %s; want not found and no line", err, buf)
	}
}

func TestOnlyAPlainEmailIsTaken(t *testing.T) {
	c, _ := newController(t)
	var refused *entity.AppAdminError
	for _, email := range []string{"", "ada", "Ada <ada@example.com>", "a b@example.com", "\u212aate@example.com", strings.Repeat("a", 250) + "@b.co"} {
		if _, err := c.Create(context.Background(), entity.CreateAppAdminRequest{Email: email}); !errors.As(err, &refused) || refused.Conflict {
			t.Errorf("%q: err = %v, want a refusal", email, err)
		}
	}
}

func TestSigningIn(t *testing.T) {
	c, db := newController(t)
	ctx, p := asSuperAdmin(), newProvider(t)
	if _, err := c.SignInURL(ctx, "st", ""); !errors.Is(err, entity.ErrAdminOIDCOff) {
		t.Fatalf("with no provider: err = %v", err)
	}
	if _, err := c.SignIn(ctx, entity.AdminSignInRequest{Code: "good"}); !errors.Is(err, entity.ErrAdminOIDCOff) {
		t.Fatalf("with no provider: err = %v", err)
	}
	if _, err := c.UpdateOIDC(ctx, p.config()); err != nil {
		t.Fatal(err)
	}
	admin, err := c.Create(ctx, entity.CreateAppAdminRequest{Email: "ada@example.com"})
	if err != nil {
		t.Fatal(err)
	}

	for callback, want := range map[string]string{"": "https://app.example/auth/admin/oidc/callback", "https://eu.example/cb": "https://eu.example/cb"} {
		to, err := c.SignInURL(ctx, "st", callback)
		u, _ := url.Parse(to)
		if err != nil || !strings.HasPrefix(to, p.URL+"/authorize?") || u.Query().Get("redirect_uri") != want ||
			u.Query().Get("scope") != "openid email profile" || u.Query().Get("state") != "st" || u.Query().Get("client_id") != "cid" {
			t.Errorf("sign-in URL = %s, %v", to, err)
		}
	}

	signIn := func(code string, info map[string]any) (entity.AdminSession, error) {
		p.info = info
		return c.SignIn(ctx, entity.AdminSignInRequest{Code: code})
	}
	ada := map[string]any{"sub": "1", "email": "ADA@example.com", "email_verified": true}
	if s, err := signIn("good", ada); s.ID != admin.ID || err != nil || p.secret != "s3cret-value" {
		t.Fatalf("signed in %+v, %v with secret %q", s, err, p.secret)
	}
	if list, _ := c.List(ctx); list[0].LastSignedInAt == nil || time.Since(*list[0].LastSignedInAt) > time.Minute {
		t.Errorf("last signed in at %v", list[0].LastSignedInAt)
	}
	if _, err := signIn("good", map[string]any{"email": "eve@example.com", "email_verified": true}); !errors.Is(err, entity.ErrAdminNotAllowed) {
		t.Errorf("a stranger: err = %v", err)
	}
	if _, err := signIn("good", map[string]any{"email": "ad\u00e5@example.com", "email_verified": true}); !errors.Is(err, entity.ErrAdminNotAllowed) {
		t.Errorf("an address outside ASCII: err = %v", err)
	}
	if _, err := signIn("good", map[string]any{"email": "ada@example.com"}); !errors.Is(err, entity.ErrAdminEmailUnverified) {
		t.Errorf("an unverified email: err = %v", err)
	}
	if _, err := signIn("bad", ada); err == nil || errors.Is(err, entity.ErrAdminNotAllowed) {
		t.Errorf("a refused code: err = %v", err)
	}
	if err := c.Delete(ctx, entity.DeleteAppAdminRequest{ID: admin.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := signIn("good", ada); !errors.Is(err, entity.ErrAdminNotAllowed) {
		t.Errorf("a deleted admin: err = %v", err)
	}

	if err := db.Migrator().DropTable(&model.AppAdmin{}); err != nil {
		t.Fatal(err)
	}
	if _, err := signIn("good", ada); err == nil || errors.Is(err, entity.ErrAdminNotAllowed) {
		t.Errorf("a database error: err = %v", err)
	}
	if err := db.Model(&model.AppAdminOIDC{}).Where("id = 1").Update("nonce", "00").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := c.SignInURL(ctx, "st", ""); err == nil || !strings.Contains(err.Error(), "client secret") {
		t.Errorf("a secret that cannot be decrypted: err = %v", err)
	}
}

func TestSavingTheProvider(t *testing.T) {
	c, db := newController(t)
	ctx, p, buf := asSuperAdmin(), newProvider(t), captureLog(t)

	if got, err := c.OIDC(ctx); err != nil || got.Enabled || got.Scopes != _defaultScopes || got.HasClientSecret {
		t.Fatalf("none saved = %+v, %v", got, err)
	}
	rq := p.config()
	rq.Icon = pngURL(t, 90)
	saved, err := c.UpdateOIDC(ctx, rq)
	if err != nil || !saved.Enabled || saved.Name != "Okta" || !saved.HasClientSecret || saved.Scopes != _defaultScopes {
		t.Fatalf("saved %+v, %v", saved, err)
	}
	raw, _ := base64.StdEncoding.DecodeString(strings.TrimPrefix(saved.Icon, _iconPrefix))
	if cfg, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil || cfg.Width != _iconSize || cfg.Height != _iconSize {
		t.Errorf("the icon is %dx%d, %v", cfg.Width, cfg.Height, err)
	}
	var row model.AppAdminOIDC
	db.First(&row)
	if strings.Contains(row.ClientSecret, "s3cret") || row.AuthURL != p.URL+"/authorize" || row.TokenURL != p.URL+"/token" || row.UserInfoURL != p.URL+"/userinfo" {
		t.Errorf("stored %+v", row)
	}
	if !strings.Contains(buf.String(), `"action":"admin.oidc.update"`) || !strings.Contains(buf.String(), `"enabled":true,"changed":["enabled","name","issuer","client_id","client_secret","scopes","icon"]`) || strings.Contains(buf.String(), "s3cret") {
		t.Errorf("audited %s", buf)
	}

	// Sent back with no secret and the same icon, both are kept.
	buf.Reset()
	rq.ClientSecret, rq.Icon, rq.Scopes = "", saved.Icon, "openid  email groups"
	again, err := c.UpdateOIDC(ctx, rq)
	if err != nil || again.Icon != saved.Icon || !again.HasClientSecret || again.Scopes != "openid email groups" {
		t.Fatalf("saved again %+v, %v", again, err)
	}
	if !strings.Contains(buf.String(), `"changed":["scopes"]`) {
		t.Errorf("audited %s", buf)
	}

	// Turned off, nothing is checked, and the settings are kept.
	rq.Enabled, rq.Icon, rq.Name = false, "", ""
	off, err := c.UpdateOIDC(ctx, rq)
	if err != nil || off.Enabled || off.Icon != "" || !off.HasClientSecret {
		t.Errorf("turned off = %+v, %v", off, err)
	}
	if _, err := c.SignInURL(ctx, "st", ""); !errors.Is(err, entity.ErrAdminOIDCOff) {
		t.Errorf("turned off, a sign-in: err = %v", err)
	}
}

// A session lasts only as long as the provider it came from: turned off,
// replaced or given a new secret, it ends, and turning it on again brings
// none back.
func TestASessionEndsWithItsProvider(t *testing.T) {
	c, _ := newController(t)
	ctx, p, other := asSuperAdmin(), newProvider(t), newProvider(t)
	if _, err := c.Create(ctx, entity.CreateAppAdminRequest{Email: "ada@example.com"}); err != nil {
		t.Fatal(err)
	}
	rq := p.config()
	save := func() {
		t.Helper()
		if _, err := c.UpdateOIDC(ctx, rq); err != nil {
			t.Fatal(err)
		}
	}
	for name, step := range map[string]struct {
		edit func()
		ends bool
	}{
		"renamed":     {func() { rq.Name = "Other" }, false},
		"turned off":  {func() { rq.Enabled = false }, true},
		"off and on":  {func() { rq.Enabled = false; save(); rq.Enabled = true }, true},
		"new secret":  {func() { rq.ClientSecret = "another" }, true},
		"another one": {func() { rq.Issuer, rq.ClientSecret = other.URL, "another" }, true},
	} {
		rq = p.config()
		save()
		p.info = map[string]any{"email": "ada@example.com", "email_verified": true}
		s, err := c.SignIn(ctx, entity.AdminSignInRequest{Code: "good"})
		if ok, _ := c.Active(ctx, s); err != nil || !ok {
			t.Fatalf("%s: signed in %+v, %v, active %v", name, s, err, ok)
		}
		rq.ClientSecret = ""
		step.edit()
		save()
		if ok, err := c.Active(ctx, s); ok == step.ends || err != nil {
			t.Errorf("%s: active = %v, %v", name, ok, err)
		}
	}
}

// The stored secret is for the provider it was entered with, and is never
// sent to another.
func TestAnotherProviderNeedsItsOwnSecret(t *testing.T) {
	p, other := newProvider(t), newProvider(t)
	for name, edit := range map[string]func(*entity.UpdateAdminOIDCRequest){
		"issuer":    func(r *entity.UpdateAdminOIDCRequest) { r.Issuer = other.URL },
		"client ID": func(r *entity.UpdateAdminOIDCRequest) { r.ClientID = "other" },
	} {
		c, _ := newController(t)
		if _, err := c.UpdateOIDC(asSuperAdmin(), p.config()); err != nil {
			t.Fatal(err)
		}
		rq := p.config()
		rq.ClientSecret = ""
		edit(&rq)
		var refused *entity.AppAdminError
		if _, err := c.UpdateOIDC(asSuperAdmin(), rq); !errors.As(err, &refused) || refused.Message != "Enter the client secret." {
			t.Errorf("another %s: err = %v", name, err)
		}
		// Saved while off, the old secret is dropped rather than kept for it.
		rq.Enabled = false
		if got, err := c.UpdateOIDC(asSuperAdmin(), rq); err != nil || got.HasClientSecret {
			t.Errorf("another %s, off: %+v, %v", name, got, err)
		}
	}
}

func TestAProviderNobodyCouldUseIsRefused(t *testing.T) {
	p := newProvider(t)
	for want, edit := range map[string]func(*entity.UpdateAdminOIDCRequest){
		"Enter the name.":                      func(r *entity.UpdateAdminOIDCRequest) { r.Name = " " },
		"Enter the issuer URL.":                func(r *entity.UpdateAdminOIDCRequest) { r.Issuer = "" },
		"Enter the client ID.":                 func(r *entity.UpdateAdminOIDCRequest) { r.ClientID = "" },
		"Enter the client secret.":             func(r *entity.UpdateAdminOIDCRequest) { r.ClientSecret = "" },
		"scopes must include openid and email": func(r *entity.UpdateAdminOIDCRequest) { r.Scopes = "openid" },
		"must be an https URL":                 func(r *entity.UpdateAdminOIDCRequest) { r.Issuer = "http://id.example" },
		"longer than 2048 bytes":               func(r *entity.UpdateAdminOIDCRequest) { r.Name = strings.Repeat("a", 2049) },
		"The icon must be a PNG":               func(r *entity.UpdateAdminOIDCRequest) { r.Icon = "https://cdn.example/x.png" },
		"at most 4096 pixels":                  func(r *entity.UpdateAdminOIDCRequest) { r.Icon = "data:image/png;base64,AAAA" },
		"larger than 2 MB": func(r *entity.UpdateAdminOIDCRequest) {
			r.Icon = "data:image/png;base64," + base64.StdEncoding.EncodeToString(make([]byte, _maxIcon+1))
		},
	} {
		c, _ := newController(t)
		rq := p.config()
		edit(&rq)
		var refused *entity.AppAdminError
		if _, err := c.UpdateOIDC(context.Background(), rq); !errors.As(err, &refused) || !strings.Contains(refused.Message, want) {
			t.Errorf("err = %v, want %q", err, want)
		}
		if got, _ := c.OIDC(context.Background()); got.Enabled {
			t.Errorf("%s: it was saved", want)
		}
	}
}

func TestDatabaseErrorsAreReturned(t *testing.T) {
	c, db := newController(t)
	ctx := context.Background()
	// Reads of the provider work, writes do not.
	if err := db.Callback().Create().Before("gorm:create").Register("fail", func(tx *gorm.DB) { _ = tx.AddError(errors.New("disk full")) }); err != nil {
		t.Fatal(err)
	}
	if _, err := c.UpdateOIDC(ctx, entity.UpdateAdminOIDCRequest{}); err == nil {
		t.Error("save the provider: no error")
	}
	if _, err := c.Create(ctx, entity.CreateAppAdminRequest{Email: "a@b.co"}); err == nil {
		t.Error("create: no error")
	}
	if err := db.Migrator().DropTable(&model.AppAdmin{}, &model.AppAdminOIDC{}); err != nil {
		t.Fatal(err)
	}
	_, listErr := c.List(ctx)
	_, oidcErr := c.OIDC(ctx)
	_, updateErr := c.UpdateOIDC(ctx, entity.UpdateAdminOIDCRequest{})
	_, urlErr := c.SignInURL(ctx, "st", "")
	for name, err := range map[string]error{"list": listErr, "oidc": oidcErr, "update": updateErr, "sign-in URL": urlErr, "delete": c.Delete(ctx, entity.DeleteAppAdminRequest{ID: 5})} {
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	bad := New(Params{Repository: repo.New(gormConn{newDB(t)}), Key: "short"})
	if _, err := bad.UpdateOIDC(ctx, entity.UpdateAdminOIDCRequest{ClientSecret: "x"}); err == nil {
		t.Error("a key that cannot encrypt: no error")
	}
}
