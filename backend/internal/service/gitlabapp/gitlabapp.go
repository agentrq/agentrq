// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package gitlabapp talks to GitLab as an OAuth application the server's
// admin registered, so that skills can be imported from the private projects
// of the person who connects it.
//
// GitLab has no installation tokens to mint per import, as GitHub's App has:
// an access token lapses after two hours and only its refresh token renews
// it. So unlike GitHub's, a connection is kept, its tokens encrypted at rest,
// and it reads with the read_api scope alone.
package gitlabapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/auth"
	"github.com/agentrq/agentrq/backend/internal/service/skillimport"
)

const (
	errClientRequired      err = "gitlabApp: clientId and clientSecret are required"
	errNoAuthorizationCode err = "GitLab did not send an authorization code; choose Connect GitLab beside a skill import to start again"
	errUnreadableToken     err = "GitLab sent a token that could not be read"
	errUnreadableAnswer    err = "GitLab sent an answer that could not be read"
)

const (
	requestTimeout = 30 * time.Second
	// stateTTL is how long a connect may take, signing in to GitLab included.
	stateTTL = 30 * time.Minute
	// Scope is all an import needs: read access to the API, which serves a
	// project's archive and files.
	Scope = "read_api"
	// WriteScope is what a git sync needs: GitLab's commits API, which
	// writes a project's files, takes the whole api scope.
	WriteScope = "api"
	// CallbackPath is where GitLab returns a person, in the web app.
	CallbackPath = "/gitlab/callback"
)

const (
	// ErrDisabled is any call while the application is not configured.
	ErrDisabled err = "connecting GitLab is not configured on this server"
	// ErrInvalidState is a connect whose state was not made for this
	// account, or is too old.
	ErrInvalidState err = "this GitLab connection link has expired or was started by another account; choose Connect GitLab beside a skill import to start again"
	// ErrRevoked is a refresh GitLab refused: the person revoked the
	// application, or the token was used up.
	ErrRevoked err = "GitLab no longer accepts this connection"
)

type (
	// Config is the admin's settings for the server's GitLab application.
	// Host is read even while it is off: public imports use it too.
	Config struct {
		Enabled      bool   `yaml:"enabled"`
		Host         string `yaml:"host"`
		ClientID     string `yaml:"clientId"`
		ClientSecret string `yaml:"clientSecret"`
	}

	// Token is what GitLab grants: an access token, until Expiry, and the
	// refresh token that renews it.
	Token struct {
		Access  string
		Refresh string
		Expiry  time.Time
		// Scope is the scopes GitLab granted, space separated.
		Scope string
	}

	// Service is the GitLab application. Every method but Enabled and Host
	// answers ErrDisabled while it is not configured.
	Service interface {
		Enabled() bool
		// Host is the GitLab skills are imported from.
		Host() string
		// AuthorizeURL is where a person approves the application; GitLab
		// brings them back to the web app with state.
		AuthorizeURL(ctx context.Context, state string) (string, error)
		// AuthorizeWriteURL is AuthorizeURL asking for WriteScope, which a
		// git sync pushes with.
		AuthorizeWriteURL(ctx context.Context, state string) (string, error)
		// NewState is the state for userID's connect, and CheckState
		// whether state is one.
		NewState(ctx context.Context, userID int64) (string, error)
		CheckState(ctx context.Context, state string, userID int64) error
		// Exchange turns the code GitLab returned into a token, and Refresh
		// renews one.
		Exchange(ctx context.Context, code string) (Token, error)
		Refresh(ctx context.Context, refreshToken string) (Token, error)
		// Username is whose token it is.
		Username(ctx context.Context, accessToken string) (string, error)
		// Revoke tells GitLab a token is no longer wanted.
		Revoke(ctx context.Context, token string) error
		// Projects are the path of each project accessToken's person may
		// push to, a Developer or more, the latest active first.
		Projects(ctx context.Context, accessToken string) ([]string, error)
	}

	service struct {
		cfg         Config
		enabled     bool
		redirectURI string
		client      *http.Client
		base        string
		now         func() time.Time
	}
)

// Check refuses settings the application could not run with. Disabled, only
// the host is checked, since public imports read it.
func Check(cfg Config) error {
	if err := skillimport.CheckGitLabHost(cfg.Host); err != nil {
		return fmt.Errorf("gitlabApp.host: %w", err)
	}
	if !cfg.Enabled {
		return nil
	}
	if strings.TrimSpace(cfg.ClientID) == "" || strings.TrimSpace(cfg.ClientSecret) == "" {
		return errClientRequired
	}
	return nil
}

// New returns the application cfg configures, returning people to
// baseURL's callback; one disabled, or with settings Check refuses, answers
// every call but Host with ErrDisabled.
func New(cfg Config, baseURL string) Service {
	cfg.Host = skillimport.GitLabHost(cfg.Host)
	cfg.ClientID, cfg.ClientSecret = strings.TrimSpace(cfg.ClientID), strings.TrimSpace(cfg.ClientSecret)
	return &service{
		cfg:         cfg,
		enabled:     cfg.Enabled && Check(cfg) == nil,
		redirectURI: strings.TrimRight(baseURL, "/") + CallbackPath,
		client:      auth.ProviderClient(&http.Client{Timeout: requestTimeout}),
		base:        "https://" + cfg.Host,
		now:         time.Now,
	}
}

func (s *service) Enabled() bool { return s.enabled }

func (s *service) Host() string { return s.cfg.Host }

func (s *service) AuthorizeURL(_ context.Context, state string) (string, error) {
	return s.authorizeURL(state, Scope)
}

func (s *service) AuthorizeWriteURL(_ context.Context, state string) (string, error) {
	return s.authorizeURL(state, WriteScope)
}

func (s *service) authorizeURL(state, scope string) (string, error) {
	if !s.enabled {
		return "", ErrDisabled
	}
	q := url.Values{
		"client_id": {s.cfg.ClientID}, "redirect_uri": {s.redirectURI}, "response_type": {"code"},
		"scope": {scope}, "state": {state},
	}
	return s.base + "/oauth/authorize?" + q.Encode(), nil
}

// A state is <user>.<expiry>.<mac>, the mac keyed by the client secret: only
// this server can make one, and only for the account that started.
func (s *service) NewState(_ context.Context, userID int64) (string, error) {
	if !s.enabled {
		return "", ErrDisabled
	}
	payload := strconv.FormatInt(userID, 10) + "." + strconv.FormatInt(s.now().Add(stateTTL).Unix(), 10)
	return payload + "." + s.mac(payload), nil
}

func (s *service) CheckState(_ context.Context, state string, userID int64) error {
	if !s.enabled {
		return ErrDisabled
	}
	i := strings.LastIndexByte(state, '.')
	if i < 0 {
		return ErrInvalidState
	}
	payload, mac := state[:i], state[i+1:]
	if subtle.ConstantTimeCompare([]byte(mac), []byte(s.mac(payload))) != 1 {
		return ErrInvalidState
	}
	uid, exp, _ := strings.Cut(payload, ".")
	expiry, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || uid != strconv.FormatInt(userID, 10) || s.now().Unix() > expiry {
		return ErrInvalidState
	}
	return nil
}

func (s *service) mac(payload string) string {
	m := hmac.New(sha256.New, []byte(s.cfg.ClientSecret))
	m.Write([]byte("agentrq-gitlab-app-state|" + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *service) Exchange(ctx context.Context, code string) (Token, error) {
	if !s.enabled {
		return Token{}, ErrDisabled
	}
	if code == "" {
		return Token{}, errNoAuthorizationCode
	}
	t, status, err := s.token(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {code}})
	if err == nil && status != http.StatusOK {
		err = fmt.Errorf("GitLab refused the authorization code (%d); choose Connect GitLab beside a skill import to start again", status)
	}
	return t, err
}

func (s *service) Refresh(ctx context.Context, refreshToken string) (Token, error) {
	if !s.enabled {
		return Token{}, ErrDisabled
	}
	t, status, err := s.token(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refreshToken}})
	switch {
	case err != nil:
		return Token{}, err
	case status == http.StatusBadRequest || status == http.StatusUnauthorized:
		return Token{}, ErrRevoked
	case status != http.StatusOK:
		return Token{}, fmt.Errorf("GitLab answered %d renewing the connection", status)
	}
	return t, nil
}

// token asks GitLab's token endpoint for a grant.
func (s *service) token(ctx context.Context, form url.Values) (Token, int, error) {
	form.Set("client_id", s.cfg.ClientID)
	form.Set("client_secret", s.cfg.ClientSecret)
	form.Set("redirect_uri", s.redirectURI)
	resp, err := s.post(ctx, "/oauth/token", form)
	if err != nil {
		return Token{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Token{}, resp.StatusCode, nil
	}
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil || body.AccessToken == "" || body.RefreshToken == "" {
		return Token{}, 0, errUnreadableToken
	}
	if body.ExpiresIn <= 0 {
		// GitLab grants two hours; one it does not state is renewed soon.
		body.ExpiresIn = 60
	}
	return Token{Access: body.AccessToken, Refresh: body.RefreshToken, Expiry: s.now().Add(time.Duration(body.ExpiresIn) * time.Second), Scope: body.Scope}, http.StatusOK, nil
}

func (s *service) Username(ctx context.Context, accessToken string) (string, error) {
	if !s.enabled {
		return "", ErrDisabled
	}
	var body struct {
		Username string `json:"username"`
	}
	status, err := s.get(ctx, "/api/v4/user", accessToken, &body)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK || body.Username == "" {
		return "", fmt.Errorf("GitLab answered %d naming who connected", status)
	}
	return body.Username, nil
}

// maxProjectPages is how many pages of 100 projects Projects reads at most.
const maxProjectPages = 10

func (s *service) Projects(ctx context.Context, accessToken string) ([]string, error) {
	if !s.enabled {
		return nil, ErrDisabled
	}
	out := []string{}
	for page := 1; page <= maxProjectPages; page++ {
		var body []struct {
			Path string `json:"path_with_namespace"`
		}
		status, err := s.get(ctx, "/api/v4/projects?membership=true&min_access_level=30&simple=true&archived=false&order_by=last_activity_at&per_page=100&page="+strconv.Itoa(page), accessToken, &body)
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, fmt.Errorf("GitLab answered %d listing your projects", status)
		}
		for _, p := range body {
			out = append(out, p.Path)
		}
		if len(body) < 100 {
			break
		}
	}
	return out, nil
}

// get reads p of the API with accessToken, decoding a 200 answer into out.
func (s *service) get(ctx context.Context, p, accessToken string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.base+p, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("User-Agent", "agentrq-gitlab-app")
	resp, err := s.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("reach GitLab: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out) != nil {
		return 0, errUnreadableAnswer
	}
	return resp.StatusCode, nil
}

func (s *service) Revoke(ctx context.Context, token string) error {
	if !s.enabled {
		return ErrDisabled
	}
	resp, err := s.post(ctx, "/oauth/revoke", url.Values{"client_id": {s.cfg.ClientID}, "client_secret": {s.cfg.ClientSecret}, "token": {token}})
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitLab answered %d revoking the connection", resp.StatusCode)
	}
	return nil
}

func (s *service) post(ctx context.Context, p string, form url.Values) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+p, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "agentrq-gitlab-app")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("reach GitLab: %w", err)
	}
	return resp, nil
}
