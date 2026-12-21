// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/data/model"
	"github.com/agentrq/agentrq/backend/internal/handler/api/middleware/clientip"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/gofiber/fiber/v3"
)

const (
	testClusterSecret  = "app-cluster-test-secret-0123456789abcdef"
	testClusterAccount = "482467435371298817"
)

// clusterReady is what cluster mode needs besides its own block: Postgres
// named in the config, every store in S3, and the bucket.
var clusterReady = map[string][]byte{
	"postgres":  []byte(`{"enabled":true,"dsn":"` + testUnreachableDSN + `"}`),
	"artifacts": []byte(`{"storage":"s3"}`),
	"skills":    []byte(`{"storage":"s3"}`),
	"pano":      []byte(`{"storage":"s3"}`),
	"hooks":     []byte(`{"storage":"s3"}`),
	"s3":        []byte(`{"endpoint":"http://127.0.0.1:1","bucket":"b","accessKey":"k","secretAccessKey":"s"}`),
}

// testUnreachableDSN names a Postgres nobody listens on: a node built on it
// keeps trying to connect its listener, and notifies nothing.
const testUnreachableDSN = "host=127.0.0.1 port=1 user=agentrq dbname=agentrq sslmode=disable connect_timeout=1"

// unreachableStore is a notifier's store with no database behind it.
var unreachableStore = notifyStore{DSN: testUnreachableDSN}

func clusterBlock(addr string) ClusterConfig {
	return ClusterConfig{Enabled: true, InstanceID: "agentrq-0", InternalAddr: addr, UpstreamAddr: "127.0.0.1:8080", Secret: testClusterSecret}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func listening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// clusterOn sets up a test app in cluster mode: the database is opened on
// SQLite first, since the config now names Postgres, which New never opens
// when it is handed a database.
func clusterOn(t *testing.T, addr string) func(*Config) {
	return func(cfg *Config) {
		db, err := openMigratedDatabase(cfg.ConfigSvc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		cfg.DB = db
		svc, err := config.Overlay(cfg.ConfigSvc, clusterReady)
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
		cfg.Idgen.Node = 7
		cfg.Network.TrustedProxies = "127.0.0.1"
		cfg.Prometheus = PrometheusConfig{Enabled: true, Token: testMetricsToken}
		cfg.Cluster = clusterBlock(addr)
	}
}

// The env vars reach the block, and a config with all cluster mode needs
// passes.
func TestClusterModeReadsItsEnvVars(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AGENTRQ_CLUSTER_ENABLED", "true")
	t.Setenv("AGENTRQ_INSTANCE_ID", "agentrq-3")
	t.Setenv("AGENTRQ_CLUSTER_INTERNAL_ADDR", "10.0.0.5:9090")
	t.Setenv("AGENTRQ_CLUSTER_UPSTREAM_ADDR", "10.0.0.5:8080")
	t.Setenv("AGENTRQ_CLUSTER_SECRET", testClusterSecret)
	t.Setenv("AGENTRQ_CLUSTER_SECRET_PREVIOUS", testClusterSecret+"-old")
	cfg, err := LoadConfig(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	want := ClusterConfig{Enabled: true, InstanceID: "agentrq-3", InternalAddr: "10.0.0.5:9090", UpstreamAddr: "10.0.0.5:8080", Secret: testClusterSecret, SecretPrevious: testClusterSecret + "-old"}
	if cfg.Cluster != want {
		t.Errorf("cluster = %+v", cfg.Cluster)
	}
	if err := checkClusterWith(t, nil, nil); err != nil {
		t.Errorf("a ready cluster config: %v", err)
	}
}

// Off by default.
func TestClusterModeIsOffByDefault(t *testing.T) {
	setConfigEnv(t)
	cfg, err := LoadConfig(bundledConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Cluster != (ClusterConfig{}) {
		t.Errorf("cluster = %+v", cfg.Cluster)
	}
}

// Each refusal names the setting that is missing.
func TestCheckClusterNamesWhatIsMissing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    map[string]string
		change map[string][]byte
		want   string
	}{
		{name: "sqlite", change: map[string][]byte{"postgres": []byte(`{"enabled":false}`)}, want: "postgres.enabled (AGENTRQ_POSTGRES_ENABLED) must be true, SQLite cannot run cluster mode"},
		{name: "no dsn", change: map[string][]byte{"postgres": []byte(`{"enabled":true,"dsn":" "}`)}, want: "postgres.dsn must be set"},
		{name: "local artifacts", change: map[string][]byte{"artifacts": []byte(`{"storage":"local"}`)}, want: "artifacts.storage must be s3: set it on /admin/config, Storage, Artifacts (AGENTRQ_ARTIFACTS_STORAGE counts only on a new server's first start)"},
		{name: "local skills", change: map[string][]byte{"skills": []byte(`{"storage":"local"}`)}, want: "skills.storage must be s3: set it on /admin/config, Features, Skills (AGENTRQ_SKILLS_STORAGE"},
		{name: "local pano", change: map[string][]byte{"pano": []byte(`{"storage":""}`)}, want: "pano.storage must be s3: set it on /admin/config, Features, Pano (AGENTRQ_PANO_STORAGE"},
		{name: "local hooks", change: map[string][]byte{"hooks": []byte(`{"storage":"local"}`)}, want: "hooks.storage must be s3: set it on /admin/config, Features, Hooks (AGENTRQ_HOOKS_STORAGE"},
		{name: "no bucket", change: map[string][]byte{"s3": []byte(`{"endpoint":"http://127.0.0.1:1","bucket":""}`)}, want: "s3.bucket must be set"},
		{name: "no node: one is leased", env: map[string]string{"MONOFLAKE_NODE": ""}},
		{name: "the highest node", env: map[string]string{"MONOFLAKE_NODE": "1023"}},
		{name: "a node past 1023", env: map[string]string{"MONOFLAKE_NODE": "1024"}, want: "idgen.node (MONOFLAKE_NODE) must be 1-1023, or unset to lease one: 1024"},
		{name: "no secret", env: map[string]string{"AGENTRQ_CLUSTER_SECRET": ""}, want: "cluster.secret (AGENTRQ_CLUSTER_SECRET) must be at least 32 bytes"},
		{name: "short secret", env: map[string]string{"AGENTRQ_CLUSTER_SECRET": strings.Repeat("s", 31)}, want: "cluster.secret (AGENTRQ_CLUSTER_SECRET)"},
		{name: "short previous", env: map[string]string{"AGENTRQ_CLUSTER_SECRET_PREVIOUS": "old"}, want: "cluster.secretPrevious (AGENTRQ_CLUSTER_SECRET_PREVIOUS)"},
		{name: "no internal address", env: map[string]string{"AGENTRQ_CLUSTER_INTERNAL_ADDR": ""}, want: "cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR)"},
		{name: "no upstream address", env: map[string]string{"AGENTRQ_CLUSTER_UPSTREAM_ADDR": ""}, want: "cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR)"},
		{name: "an internal address without a port", env: map[string]string{"AGENTRQ_CLUSTER_INTERNAL_ADDR": "10.0.0.5:"}, want: "cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) must be a host:port, or :port"},
		{name: "a port-only internal address on the public port", env: map[string]string{"PORT": "3000", "AGENTRQ_CLUSTER_INTERNAL_ADDR": ":3000"}, want: "must not use the public port (3000)"},
		{name: "an upstream address without a port", env: map[string]string{"AGENTRQ_CLUSTER_UPSTREAM_ADDR": "10.0.0.5:"}, want: "cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR)"},
		{name: "no port", env: map[string]string{"AGENTRQ_CLUSTER_INTERNAL_ADDR": "10.0.0.5"}, want: "cluster.internalAddr"},
		{name: "no trusted proxies", env: map[string]string{"AGENTRQ_TRUSTED_PROXIES": " "}, want: "network.trustedProxies must name the cluster proxy's addresses: set it on /admin/config, Security, Network"},
		{name: "the public port", env: map[string]string{"PORT": "3000", "AGENTRQ_CLUSTER_INTERNAL_ADDR": "10.0.0.5:3000"}, want: "cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) must not use the public port (3000)"},
		{name: "ssl on", env: map[string]string{"AGENTRQ_SSL_ENABLED": "true"}, want: "cluster: ssl.enabled must be off, as TLS is terminated in front of the instances, which obtain no certificates: turn it off on /admin/config, Security, SSL (AGENTRQ_SSL_ENABLED counts only on a new server's first start)"},
		{name: "ssl stored on", change: map[string][]byte{"ssl": []byte(`{"enabled":true}`)}, want: "ssl.enabled must be off"},
		{name: "no instance id: it defaults from the node", env: map[string]string{"AGENTRQ_INSTANCE_ID": " "}},
		{name: "port-only addresses: the host is detected at startup", env: map[string]string{"AGENTRQ_CLUSTER_UPSTREAM_ADDR": ":8080", "AGENTRQ_CLUSTER_INTERNAL_ADDR": ":9090"}},
		{name: "a leftover proxy URL is ignored", env: map[string]string{"AGENTRQ_CLUSTER_PROXY_URL": "http://proxy.internal:9091"}},
		{name: "443 and 80 are not the public port", env: map[string]string{"PORT": "3000", "AGENTRQ_CLUSTER_INTERNAL_ADDR": "10.0.0.5:443"}},
		{name: "a 32-byte secret is enough", env: map[string]string{"AGENTRQ_CLUSTER_SECRET": strings.Repeat("s", 32), "AGENTRQ_CLUSTER_SECRET_PREVIOUS": strings.Repeat("p", 32)}},
		{name: "store name in any case", change: map[string][]byte{"hooks": []byte(`{"storage":" S3 "}`)}},
		{name: "AWS's endpoint, left unset", change: map[string][]byte{"s3": []byte(`{"endpoint":"","bucket":"b"}`)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkClusterWith(t, tc.env, tc.change)
			if tc.want == "" {
				if err != nil {
					t.Errorf("refused: %v", err)
				}
				return
			}
			if err == nil || !strings.HasPrefix(err.Error(), "cluster: ") || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

// A refusal for a stored setting says where on /admin/config it is changed,
// and that its env var counts only on a new server's first start.
func TestCheckClusterStoredSettingsPointToAdminConfig(t *testing.T) {
	for _, tc := range []struct {
		name   string
		env    map[string]string
		change map[string][]byte
		is     error
		tab    string
		envVar string
	}{
		{name: "trusted proxies", env: map[string]string{"AGENTRQ_TRUSTED_PROXIES": ""}, is: ErrClusterNeedsTrustedProxies, tab: "Security, Network", envVar: "AGENTRQ_TRUSTED_PROXIES"},
		{name: "artifacts", change: map[string][]byte{"artifacts": []byte(`{"storage":"local"}`)}, is: ErrClusterStorageNotS3, tab: "Storage, Artifacts", envVar: "AGENTRQ_ARTIFACTS_STORAGE"},
		{name: "skills", change: map[string][]byte{"skills": []byte(`{"storage":"local"}`)}, is: ErrClusterStorageNotS3, tab: "Features, Skills", envVar: "AGENTRQ_SKILLS_STORAGE"},
		{name: "pano", change: map[string][]byte{"pano": []byte(`{"storage":"local"}`)}, is: ErrClusterStorageNotS3, tab: "Features, Pano", envVar: "AGENTRQ_PANO_STORAGE"},
		{name: "hooks", change: map[string][]byte{"hooks": []byte(`{"storage":"local"}`)}, is: ErrClusterStorageNotS3, tab: "Features, Hooks", envVar: "AGENTRQ_HOOKS_STORAGE"},
		{name: "bucket", change: map[string][]byte{"s3": []byte(`{"endpoint":"https://s3.example","bucket":""}`)}, is: ErrClusterNeedsBucket, tab: "Storage, S3", envVar: "AGENTRQ_S3_BUCKET"},
		{name: "ssl", change: map[string][]byte{"ssl": []byte(`{"enabled":true}`)}, is: ErrClusterSSL, tab: "Security, SSL", envVar: "AGENTRQ_SSL_ENABLED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkClusterWith(t, tc.env, tc.change)
			if !errors.Is(err, tc.is) {
				t.Fatalf("err = %v, want %v", err, tc.is)
			}
			msg := err.Error()
			if !strings.Contains(msg, "/admin/config, "+tc.tab+" (") {
				t.Errorf("err = %q, want it to name /admin/config, %s", msg, tc.tab)
			}
			if !strings.Contains(msg, tc.envVar) || !strings.HasSuffix(msg, "only on a new server's first start)") {
				t.Errorf("err = %q, want %s to count only on a first start", msg, tc.envVar)
			}
		})
	}
}

// checkClusterWith is checkClusterConfig with env changed after the ready
// env is set.
func checkClusterWith(t *testing.T, env map[string]string, change map[string][]byte) error {
	t.Helper()
	setConfigEnv(t)
	t.Setenv("MONOFLAKE_NODE", "7")
	t.Setenv("AGENTRQ_CLUSTER_ENABLED", "true")
	t.Setenv("AGENTRQ_INSTANCE_ID", "agentrq-0")
	t.Setenv("AGENTRQ_CLUSTER_INTERNAL_ADDR", "10.0.0.5:9090")
	t.Setenv("AGENTRQ_CLUSTER_UPSTREAM_ADDR", "10.0.0.5:8080")
	t.Setenv("AGENTRQ_CLUSTER_SECRET", testClusterSecret)
	t.Setenv("AGENTRQ_TRUSTED_PROXIES", "10.0.0.2")
	for k, v := range env {
		t.Setenv(k, v)
	}
	blocks := map[string][]byte{}
	for k, v := range clusterReady {
		blocks[k] = v
	}
	for k, v := range change {
		blocks[k] = v
	}
	svc, err := config.Overlay(bundledConfig(t), blocks)
	if err != nil {
		t.Fatal(err)
	}
	return checkConfig(svc)
}

type failingPopulate struct {
	config.Service
	key string
}

func (f failingPopulate) Populate(key string, dst any) error {
	if key == f.key {
		return errors.New("bad yaml")
	}
	return f.Service.Populate(key, dst)
}

// A block checkCluster cannot read is named.
func TestCheckClusterNamesABlockItCannotRead(t *testing.T) {
	setConfigEnv(t)
	base := bundledConfig(t)
	cfg := Config{Cluster: clusterBlock("10.0.0.5:9090")}
	cfg.Idgen.Node = 7
	cfg.Network.TrustedProxies = "10.0.0.2"
	ready, _ := config.Overlay(base, clusterReady)
	for key, want := range map[string]string{"postgres": "cluster: postgres: bad yaml", "skills": "cluster: skills: bad yaml", "s3": "cluster: s3.bucket must be set"} {
		if err := checkCluster(cfg, failingPopulate{ready, key}); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s: %v", key, err)
		}
	}
	if err := checkCluster(cfg, ready); err != nil {
		t.Errorf("ready: %v", err)
	}
}

// Cluster mode off: no listener opens even with an address set, nothing of
// it is wired, /internal/v1/* is not served, and a stamped account is not
// recorded anywhere.
func TestClusterModeOffAddsNothing(t *testing.T) {
	addr := freeAddr(t)
	db := clusterDB(t)
	a := newTestApp(t, func(cfg *Config) {
		cfg.DB = db
		cfg.Cluster = clusterBlock(addr)
		cfg.Cluster.Enabled = false
		cfg.Network.TrustedProxies = "127.0.0.1"
		cfg.Auth.RootAccessToken = testRootToken
	})
	if a.cluster != nil {
		t.Fatal("cluster mode off built the cluster node")
	}
	// The bus forwards nothing: an event with no page open here is dropped,
	// as before cluster mode.
	if a.bus.Forwarding() {
		t.Error("cluster mode off set a forwarder on the bus")
	}
	if listening(addr) {
		t.Errorf("something listens on %s", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("the internal address is taken: %v", err)
	}
	_ = ln.Close()
	for _, path := range []string{"/internal/v1/ping", "/internal/v1/accounts/" + testClusterAccount + "/release", "/internal/v1/deliver", "/internal/v1/crud", "/api/v1/events/stream"} {
		code, body := proxiedGet(t, a, path)
		if strings.Contains(body, `"instanceId"`) {
			t.Errorf("GET %s = %d %s: an internal route is served", path, code, body)
		}
	}
	// Slack's routes are served as always, by the Slack controller itself.
	if code, _ := proxiedGet(t, a, "/slack/events"); code != http.StatusMethodNotAllowed {
		t.Errorf("GET /slack/events = %d, want Slack's own 405", code)
	}
	// Admin stats count this instance, as before cluster mode, and cluster
	// mode's table is not made.
	if got := adminStats(t, a); got != `{"mcpConnections":0,"machines":0,"users":[]}` {
		t.Errorf("admin stats = %s", got)
	}
	if db.Conn(context.Background()).Migrator().HasTable(&model.ClusterStreamCount{}) {
		t.Error("cluster mode off made the cluster_stream_counts table")
	}
}

const testRootToken = "app-cluster-test-root-token"

// adminTokens is the operator's token on each app, signed in once: sign-ins
// are throttled.
var adminTokens = map[*App]string{}

// adminStats signs in as the operator, once per app, and reads the admin
// stats.
func adminStats(t *testing.T, a *App) string {
	t.Helper()
	code, body := adminGet(t, a, "/admin/v1/stats")
	if code != http.StatusOK {
		t.Fatalf("admin stats = %d %s", code, body)
	}
	return body
}

// adminGet signs in as the operator, once per app, and reads path.
func adminGet(t *testing.T, a *App, path string) (int, string) {
	t.Helper()
	serve := func(req *http.Request) (int, []byte) {
		req.RemoteAddr = "192.0.2.1:40000"
		rec := httptest.NewRecorder()
		a.server.(http.Handler).ServeHTTP(rec, req)
		return rec.Code, rec.Body.Bytes()
	}
	if adminTokens[a] == "" {
		login := httptest.NewRequest(http.MethodPost, "http://localhost/auth/admin/login", strings.NewReader(`{"rootToken":"`+testRootToken+`"}`))
		login.Header.Set("Content-Type", "application/json")
		code, body := serve(login)
		var out struct{ Token string }
		if err := json.Unmarshal(body, &out); code != http.StatusOK || err != nil {
			t.Fatalf("admin login = %d %s", code, body)
		}
		adminTokens[a] = out.Token
		t.Cleanup(func() { delete(adminTokens, a) })
	}
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
	req.Header.Set("Authorization", "Bearer "+adminTokens[a])
	code, body := serve(req)
	return code, string(body)
}

// proxiedGet sends a request as the trusted proxy would: from 127.0.0.1,
// for a client it names in X-Real-IP, stamped with the account.
func proxiedGet(t *testing.T, a *App, path string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "http://localhost"+path, nil)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Header.Set("X-Real-IP", "203.0.113.5")
	req.Header.Set(clusterauth.HeaderAccount, testClusterAccount)
	ctx, cancel := context.WithTimeout(req.Context(), 300*time.Millisecond)
	defer cancel()
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, req.WithContext(ctx))
	body, _ := io.ReadAll(rec.Body)
	return rec.Code, string(body)
}

// Cluster mode on, end to end: the internal listener answers a signed ping
// and refuses an unsigned one, counting it; an account the proxy stamps is
// recorded, on a mux route and a Fiber route alike, and from the trusted
// proxy only; the metrics show both; shutdown closes the internal port.
func TestClusterModeOn(t *testing.T) {
	a, err := New(testConfig(t, clusterOn(t, "127.0.0.1:0"), func(cfg *Config) {
		cfg.Auth.RootAccessToken = testRootToken
	}))
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = a.Shutdown(context.Background())
		}
	})
	if a.cluster == nil {
		t.Fatal("cluster mode on built no node")
	}
	addr := a.cluster.listener.Addr().String()

	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	ping := func(signed bool) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/internal/v1/ping", nil)
		if signed {
			req.Header = signer.Sign(context.Background(), http.MethodGet, "/internal/v1/ping", "", nil)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	// The listener may still be starting.
	deadline := time.Now().Add(5 * time.Second)
	for !listening(addr) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if code, body := ping(true); code != http.StatusOK || body != `{"instanceId":"agentrq-0","protocol":"1"}` {
		t.Errorf("signed ping = %d %s", code, body)
	}
	if code, body := ping(false); code != http.StatusBadRequest || body != `{"error":"cluster_protocol_unsupported"}` {
		t.Errorf("unsigned ping = %d %q", code, body)
	}

	// Admin stats sum the counts in the database: this instance wrote its
	// own as it started.
	if got, want := adminStats(t, a), `{"mcpConnections":0,"machines":0,"users":[],`+
		`"cluster":{"instances":["agentrq-0"],"missing":[],"partial":false}}`; got != want {
		t.Errorf("admin stats = %s, want %s", got, want)
	}
	// Slack's routes are served in cluster mode too.
	if code, _ := proxiedGet(t, a, "/slack/events"); code != http.StatusMethodNotAllowed {
		t.Errorf("GET /slack/events = %d, want Slack's own 405", code)
	}

	// Not on the public router, in cluster mode either.
	if _, body := proxiedGet(t, a, "/internal/v1/ping"); strings.Contains(body, `"instanceId"`) {
		t.Errorf("the public router serves the ping: %s", body)
	}
	a.cluster.owned.Release(482467435371298817)
	// The account stream is a mux route, ahead of Fiber.
	proxiedGet(t, a, "/api/v1/events/stream")
	if !a.cluster.owned.Owns(482467435371298817) {
		t.Error("an SSE route did not record the account")
	}
	a.cluster.owned.Release(482467435371298817)
	proxiedGet(t, a, "/api/v1/workspaces")
	if !a.cluster.owned.Owns(482467435371298817) {
		t.Error("a Fiber route did not record the account")
	}
	// Anyone but the proxy is not believed.
	req := httptest.NewRequest(http.MethodGet, "http://localhost/api/v1/workspaces", nil)
	req.RemoteAddr = "198.51.100.7:40000"
	req.Header.Set(clusterauth.HeaderAccount, "99")
	// Naming the proxy in the forwarding headers does not make it the proxy.
	req.Header.Set("X-Real-IP", "127.0.0.1")
	req.Header.Set("X-Forwarded-For", "127.0.0.1")
	a.server.(http.Handler).ServeHTTP(httptest.NewRecorder(), req)
	if a.cluster.owned.Owns(99) {
		t.Error("an account from an untrusted peer was recorded")
	}

	// The proxy releases the account: it leaves the owned set, idempotently,
	// and nobody else's does; a release unsigned or signed for another
	// account changes nothing.
	a.cluster.owned.Record(7)
	release := func(signedFor string) (int, string) {
		path := "/internal/v1/accounts/" + testClusterAccount + "/release"
		req, _ := http.NewRequest(http.MethodPost, "http://"+addr+path, nil)
		if signedFor != "" {
			req.Header = signer.Sign(context.Background(), http.MethodPost, path, signedFor, nil)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(body)
	}
	if code, _ := release(""); code != http.StatusBadRequest || !a.cluster.owned.Owns(482467435371298817) {
		t.Errorf("an unsigned release = %d, owned %v", code, a.cluster.owned.Owns(482467435371298817))
	}
	if code, _ := release("7"); code != http.StatusBadRequest || !a.cluster.owned.Owns(482467435371298817) || !a.cluster.owned.Owns(7) {
		t.Errorf("a release signed for another account = %d", code)
	}
	for range 2 {
		if code, body := release(testClusterAccount); code != http.StatusOK || body != `{"account":"`+testClusterAccount+`","acpLinks":0,"mcpServers":0}` {
			t.Errorf("release = %d %s", code, body)
		}
	}
	if a.cluster.owned.Owns(482467435371298817) || !a.cluster.owned.Owns(7) {
		t.Errorf("after the release: released account owned %v, another %v", a.cluster.owned.Owns(482467435371298817), a.cluster.owned.Owns(7))
	}

	// The metrics: the owned set's size, the refusal by reason, releases.
	scrape := httptest.NewRequest(http.MethodGet, "http://localhost/metrics?prometheus_token="+testMetricsToken, nil)
	rec := httptest.NewRecorder()
	a.server.(http.Handler).ServeHTTP(rec, scrape)
	metrics := rec.Body.String()
	for _, want := range []string{
		"agentrq_cluster_owned_accounts{app_version=",
		`agentrq_cluster_internal_refusals_total{app_version=`,
		`reason="protocol"} 2`, // the unsigned ping and release
		`agentrq_cluster_stream_counts_total{app_version=`,
		`op="write",result="ok"} 1`,
		`op="read",result="ok"} 1`,
		`op="delete",result="error"} 0`,
		`agentrq_cluster_notify_total{app_version=`,
		`kind="crud",result="applied"} 0`,
		`kind="event",result="dropped_overflow"} 0`,
		`agentrq_cluster_notify_listening{app_version=`,
		`agentrq_cluster_released_total{app_version=`,
		`agentrq_cluster_accounts_claimed_away_total{app_version=`,
		`kind="acp_link"} 0`,
		`kind="mcp_server"} 0`,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("metrics lack %s", want)
		}
	}
	if !regexp.MustCompile(`(?m)^agentrq_cluster_owned_accounts\{[^}]*\} 1$`).MatchString(metrics) {
		t.Errorf("owned accounts not exported as 1")
	}
	if !regexp.MustCompile(`(?m)^agentrq_cluster_releases_total\{[^}]*\} 2$`).MatchString(metrics) {
		t.Errorf("releases not exported as 2")
	}

	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	stopped = true
	if listening(addr) {
		t.Errorf("the internal listener still answers on %s after shutdown", addr)
	}
}

// A taken internal address stops the start.
func TestATakenInternalAddressStopsTheStart(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := New(testConfig(t, clusterOn(t, ln.Addr().String()))); err == nil || !strings.HasPrefix(err.Error(), "cluster: listen on cluster.internalAddr: ") {
		t.Errorf("err = %v", err)
	}
}

// New refuses cluster mode as checkConfig does.
func TestNewRefusesAClusterModeItCannotRun(t *testing.T) {
	_, err := New(testConfig(t, func(cfg *Config) { cfg.Cluster = clusterBlock("127.0.0.1:0") }))
	if err == nil || !strings.Contains(err.Error(), "postgres.enabled") {
		t.Errorf("err = %v", err)
	}
}

// A start that fails after the internal address is bound lets it go.
func TestAFailedStartReleasesTheInternalAddress(t *testing.T) {
	failing := errors.New("will not start")
	withAddOns(t, addon.AddOn{Name: "stubborn", Block: "stubborn", Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{Start: func(context.Context) error { return failing }}, nil
	}})
	addr := freeAddr(t)
	_, err := New(testConfig(t, clusterOn(t, addr), func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{"stubborn": []byte("enabled: true\n")})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}))
	if !errors.Is(err, failing) {
		t.Fatalf("err = %v", err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatalf("the internal address is still taken: %v", err)
	}
	_ = ln.Close()
}

// A listener that cannot serve is logged, not a panic.
func TestAnInternalListenerThatCannotServeReturns(t *testing.T) {
	clients, _ := clientip.New("", "")
	n, err := newClusterNode(clusterBlock("127.0.0.1:0"), clients, clusterHeld{}, newClusterMetrics(nil), nil, eventbus.New(), unreachableStore)
	if err != nil {
		t.Fatal(err)
	}
	_ = n.listener.Close()
	n.listener = brokenListener{n.listener}
	done := make(chan struct{})
	go func() { n.listen(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("listen on a closed listener did not return")
	}
}

// brokenListener fails every accept with an error that is not a close.
type brokenListener struct{ net.Listener }

func (brokenListener) Accept() (net.Conn, error) { return nil, errors.New("accept failed") }

// An internal call still running when the shutdown deadline passes does not
// fail the shutdown: it is logged, and the rest of the shutdown goes on.
func TestShutdownGoesOnPastASlowInternalCall(t *testing.T) {
	clients, _ := clientip.New("", "")
	n, err := newClusterNode(clusterBlock("127.0.0.1:0"), clients, clusterHeld{}, newClusterMetrics(nil), nil, eventbus.New(), unreachableStore)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	entered := make(chan struct{})
	n.internal.Get("/internal/v1/slow", func(c fiber.Ctx) error {
		close(entered)
		<-release
		return nil
	})
	n.serve()
	addr := n.listener.Addr().String()
	for deadline := time.Now().Add(5 * time.Second); !listening(addr) && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
	}
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:rp-0"})
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/internal/v1/slow", nil)
	req.Header = signer.Sign(context.Background(), http.MethodGet, "/internal/v1/slow", "", nil)
	go func() {
		if res, err := http.DefaultClient.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	<-entered
	defer close(release)

	var got steps
	a := &App{server: &orderedServer{steps: &got}, cluster: n, cancel: func() { got = append(got, "cancel app context") }}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := a.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown = %v", err)
	}
	if strings.Join(got, ",") != "drain http,cancel app context" {
		t.Errorf("steps %v", got)
	}
}

// With cluster mode off, ssl on is as it was: the config passes, the
// cluster block left as cluster mode would refuse it included, and a single
// instance starts with no cluster node.
func TestSSLWithClusterModeOffIsUnchanged(t *testing.T) {
	setConfigEnv(t)
	t.Setenv("AGENTRQ_SSL_ENABLED", "true")
	t.Setenv("AGENTRQ_CLUSTER_INTERNAL_ADDR", "10.0.0.5:443")
	svc := bundledConfig(t)
	cfg, err := LoadConfig(svc)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SSL.Enabled || cfg.Cluster.Enabled {
		t.Fatalf("ssl %v, cluster %v", cfg.SSL.Enabled, cfg.Cluster.Enabled)
	}
	if err := checkConfig(svc); err != nil {
		t.Errorf("ssl with cluster mode off refused: %v", err)
	}
	a := newTestApp(t, func(cfg *Config) { cfg.SSL.Enabled = true })
	if a.cluster != nil {
		t.Error("ssl with cluster mode off built a cluster node")
	}
}

// The auth cookie is Secure in cluster mode unless app.cookieSecure says
// otherwise: ssl is off there because TLS is terminated in front of the
// instances, not because the site is plain http.
func TestTheCookieIsSecureInClusterMode(t *testing.T) {
	for _, tc := range []struct {
		name         string
		ssl, cluster bool
		set          string
		want         bool
	}{
		{name: "plain"},
		{name: "ssl", ssl: true, want: true},
		{name: "cluster mode", cluster: true, want: true},
		{name: "cluster mode, set off", cluster: true, set: " No ", want: false},
		{name: "set on", set: "yes", want: true},
		{name: "ssl, set off", ssl: true, set: "0"},
	} {
		var cfg Config
		cfg.SSL.Enabled, cfg.Cluster.Enabled, cfg.App.CookieSecure = tc.ssl, tc.cluster, tc.set
		if got := effectiveCookieSecure(cfg); got != tc.want {
			t.Errorf("%s: secure = %v, want %v", tc.name, got, tc.want)
		}
	}
}
