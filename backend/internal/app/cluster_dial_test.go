// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/internal/controller/clusternotify"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/handler/internalapi"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
	"github.com/jackc/pgx/v5"
	"github.com/mustafaturan/monoflake"
)

// An instance in cluster mode shares only Postgres and S3 with the others:
// it never calls another instance or the cluster proxy. These tests stand
// a listener in front of each place an instance could connect to, and
// record every connection: the database and the object store forward or
// answer, and every address another instance or the proxy could be reached
// at only records. Any HTTP client built on the default transport is
// recorded where it dials, too.

// dialTarget is a listener standing for one place an instance may connect
// to, or must not: it records the peer of every connection it accepts,
// and forwards it to upstream, answers it with serve, or closes it.
type dialTarget struct {
	name string
	ln   net.Listener
	mu   sync.Mutex
	from []string
}

func (d *dialTarget) addr() string { return d.ln.Addr().String() }

func (d *dialTarget) accepted() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.from)
}

// Accept records the connection's peer: dialTarget is the listener an
// httptest server serves the object store on.
func (d *dialTarget) Accept() (net.Conn, error) {
	c, err := d.ln.Accept()
	if err == nil {
		d.mu.Lock()
		d.from = append(d.from, c.RemoteAddr().String())
		d.mu.Unlock()
	}
	return c, err
}

func (d *dialTarget) Close() error   { return d.ln.Close() }
func (d *dialTarget) Addr() net.Addr { return d.ln.Addr() }

func listenTarget(t *testing.T, name string) *dialTarget {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d := &dialTarget{name: name, ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	return d
}

// decoyTarget records and closes: nothing may connect to it.
func decoyTarget(t *testing.T, name string) *dialTarget {
	d := listenTarget(t, name)
	go func() {
		for {
			c, err := d.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	return d
}

// forwardTarget records and forwards every connection to upstream; with
// no upstream answering, it closes the connection.
func forwardTarget(t *testing.T, name, upstream string) *dialTarget {
	d := listenTarget(t, name)
	var conns sync.WaitGroup
	t.Cleanup(conns.Wait)
	go func() {
		for {
			c, err := d.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			go func() {
				defer conns.Done()
				defer func() { _ = c.Close() }()
				up, err := net.DialTimeout("tcp", upstream, time.Second)
				if err != nil {
					return
				}
				defer func() { _ = up.Close() }()
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(up, c); done <- struct{}{} }()
				go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
				<-done
			}()
		}
	}()
	t.Cleanup(func() { _ = d.Close() })
	return d
}

// objectStoreTarget is an S3 endpoint that records every connection and
// finds nothing.
func objectStoreTarget(t *testing.T) *dialTarget {
	d := listenTarget(t, "s3")
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `<Error><Code>NoSuchKey</Code></Error>`)
	}))
	_ = srv.Listener.Close()
	srv.Listener = d
	srv.Start()
	t.Cleanup(srv.Close)
	return d
}

// httpDials records the address every dial through the default HTTP
// transport goes to, http.DefaultClient's and every client built without a
// transport of its own, while a test runs.
type httpDials struct {
	mu      sync.Mutex
	targets []string
}

func recordHTTPDials(t *testing.T) *httpDials {
	t.Helper()
	rec := &httpDials{}
	was := http.DefaultTransport
	tr := was.(*http.Transport).Clone()
	dial := (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		rec.mu.Lock()
		rec.targets = append(rec.targets, addr)
		rec.mu.Unlock()
		return dial(ctx, network, addr)
	}
	http.DefaultTransport = tr
	t.Cleanup(func() {
		http.DefaultTransport = was
		tr.CloseIdleConnections()
	})
	return rec
}

func (h *httpDials) dialed() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.targets)
}

// clusterWorld is what an instance under test can reach: the database and
// the object store, and the decoys standing for every other instance and
// the cluster proxy.
type clusterWorld struct {
	postgres, s3 *dialTarget
	decoys       []*dialTarget
	http         *httpDials
}

// strays lists every connection to anything but the database and the
// object store: an HTTP dial elsewhere, or a decoy that was connected to.
func (w *clusterWorld) strays() []string {
	var out []string
	for _, addr := range w.http.dialed() {
		if addr != w.postgres.addr() && addr != w.s3.addr() {
			out = append(out, "an HTTP dial to "+addr)
		}
	}
	for _, d := range w.decoys {
		for _, from := range d.accepted() {
			out = append(out, d.name+" ("+d.addr()+") accepted a connection from "+from)
		}
	}
	return out
}

// proxyClient is the cluster proxy's side in these tests: a transport of
// its own, so the recorder never counts the test's calls as an instance's.
var proxyClient = &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 10 * time.Second}

// proxyCall sends a call the cluster proxy signed, for account unless it is
// empty, to the internal listener at addr.
func proxyCall(t *testing.T, addr, method, path, account string, body []byte) (int, string) {
	t.Helper()
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:0"})
	req, _ := http.NewRequest(method, "http://"+addr+path, strings.NewReader(string(body)))
	req.Header = signer.Sign(context.Background(), method, path, account, body)
	res, err := proxyClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out)
}

// clusterAppIn is a cluster-mode instance on Postgres, reached through
// dsn, with world's object store, public at upstream, and Slack linked.
func clusterAppIn(t *testing.T, w *clusterWorld, dsn, upstream string) *App {
	t.Helper()
	blocks := maps.Clone(clusterReady)
	blocks["sqlite"] = sqliteOff["sqlite"]
	blocks["s3"] = []byte(`{"endpoint":"http://` + w.s3.addr() + `","bucket":"b","accessKey":"k","secretAccessKey":"s"}`)
	blocks["postgres"] = []byte(`{"enabled":true,"dsn":` + strconv.Quote(dsn) + `}`)
	a, err := New(testConfig(t, func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, blocks)
		if err != nil {
			t.Fatal(err)
		}
		db, err := openMigratedDatabase(svc)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close(context.Background()) })
		seedSlack(t, db)
		cfg.ConfigSvc, cfg.DB = svc, db
		cfg.Idgen.Node = 7
		cfg.Network.TrustedProxies = "127.0.0.1"
		cfg.Prometheus = PrometheusConfig{Enabled: true, Token: testMetricsToken}
		cfg.Auth.RootAccessToken = testRootToken
		cfg.Cluster = clusterBlock(freeAddr(t))
		cfg.Cluster.UpstreamAddr = upstream
		slackOn(cfg)
	}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Shutdown(context.Background()) })
	return a
}

// Every cluster path an instance runs, end to end on Postgres, connects to
// the database and the object store only. Another instance is in the live
// list, at addresses that only record; the instance's own public address
// records too. While it serves, the instance sends an event for an account
// another instance owns, answers the Slack lookup, counts every instance's
// streams for admin stats, beats and answers the members route, releases an
// account, and is fenced; then it shuts down.
func TestAClusterInstanceDialsOnlyPostgresAndS3(t *testing.T) {
	dsn := freshPostgres(t)
	pgcfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	w := &clusterWorld{
		postgres: forwardTarget(t, "postgres", net.JoinHostPort(pgcfg.Host, strconv.Itoa(int(pgcfg.Port)))),
		s3:       objectStoreTarget(t),
		http:     recordHTTPDials(t),
	}
	self := decoyTarget(t, "this instance's public address")
	peerPublic, peerInternal := decoyTarget(t, "another instance's public address"), decoyTarget(t, "another instance's internal address")
	w.decoys = []*dialTarget{self, peerPublic, peerInternal}
	// Last key wins: the instance reaches the database through the target.
	via := dsn + " host=127.0.0.1 port=" + strconv.Itoa(w.postgres.ln.Addr().(*net.TCPAddr).Port)

	// The other instance beats from the test's own connection, not the
	// instance's, so it is listed beside it.
	direct, err := openPostgres(t, dsn).DB()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	beating := make(chan struct{})
	beat := func() error {
		_, err := direct.ExecContext(ctx, `INSERT INTO cluster_instances (instance_id, upstream_addr, internal_addr, started_at, last_seen, draining)
VALUES ('agentrq-1', $1, $2, now(), now(), false)
ON CONFLICT (instance_id) DO UPDATE SET last_seen = now()`, peerPublic.addr(), peerInternal.addr())
		return err
	}

	a := clusterAppIn(t, w, via, self.addr())
	n := a.cluster
	go func() {
		defer close(beating)
		for {
			if err := beat(); err != nil && ctx.Err() == nil {
				t.Errorf("the other instance's beat: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(300 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { stop(); <-beating })
	internal := n.listener.Addr().String()

	// Heartbeats, and the members route: listed beside the other instance.
	waitMembers(t, 20*time.Second, "a list in force naming both", func() bool {
		if n.accounts.Fenced() {
			return false
		}
		_, body := proxyCall(t, internal, http.MethodGet, "/internal/v1/members", "", nil)
		return strings.Contains(body, `"id":"agentrq-0"`) && strings.Contains(body, peerInternal.addr())
	})

	// An event for an account the other instance owns goes through the
	// database.
	elsewhere := testEventAccount + 5
	a.bus.Publish(7, monoflake.ID(elsewhere).String(), eventbus.Event{Type: "task.updated", Payload: map[string]string{"id": "x"}})
	waitUntil(t, "the event published", func() bool {
		return noticeCount(a, entity.ClusterNoticeEvent, clusternotify.Published) == 1 &&
			noticeCount(a, entity.ClusterNoticeEvent, clusternotify.DroppedSelf) == 1
	})

	// The Slack lookup.
	body := "command=%2Ft&channel_id=" + testSlackChannel + "&text=ship"
	ts, sig := signSlack(body)
	ask, _ := json.Marshal(map[string]string{"path": "/slack/commands", "contentType": "application/x-www-form-urlencoded", "timestamp": ts, "signature": sig, "body": base64.StdEncoding.EncodeToString([]byte(body))})
	if code, got := proxyCall(t, internal, http.MethodPost, internalapi.SlackAccountPath, "", ask); code != http.StatusOK || got != `{"account":"`+testClusterAccount+`"}` {
		t.Errorf("slack lookup = %d %s", code, got)
	}

	// Admin counts, across instances.
	if got := adminStats(t, a); !strings.Contains(got, `"cluster":{"instances":["agentrq-0"]`) {
		t.Errorf("admin stats = %s", got)
	}

	// A release.
	if code, got := proxiedGet(t, a, "/api/v1/workspaces"); code == http.StatusServiceUnavailable || !n.owned.Owns(testEventAccount) {
		t.Fatalf("a stamped request = %d %s, owned %v", code, got, n.owned.Owns(testEventAccount))
	}
	if code, got := proxyCall(t, internal, http.MethodPost, "/internal/v1/accounts/"+testClusterAccount+"/release", testClusterAccount, nil); code != http.StatusOK {
		t.Errorf("release = %d %s", code, got)
	}

	// A fence: a list in force names only the other instance.
	if _, err := direct.Exec(`INSERT INTO cluster_member_lists (epoch, members, effective_at, published_at)
VALUES (1000, jsonb_build_array(jsonb_build_object('id', 'agentrq-1', 'upstreamAddr', $1::text, 'internalAddr', $2::text)), now(), now())`, peerPublic.addr(), peerInternal.addr()); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the fence", func() bool { return n.accounts.Fenced() })
	// A tick or two fenced: the sweep runs again on each.
	time.Sleep(2 * time.Second)

	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strays := w.strays(); len(strays) > 0 {
		t.Errorf("a cluster instance connected to something other than Postgres and S3:\n%s", strings.Join(strays, "\n"))
	}
	// The recording saw the instance at work: its pool and its listener.
	if got := len(w.postgres.accepted()); got < 2 {
		t.Errorf("%d connections to the database recorded", got)
	}
}

// The check fails on a regression: an instance's add-on that calls another
// instance, through http.DefaultClient or a transport of its own, as a
// client for the cluster proxy would, is caught both where it dials and
// where it lands.
func TestTheDialCheckCatchesACallToAnotherInstance(t *testing.T) {
	w := &clusterWorld{
		postgres: forwardTarget(t, "postgres", "127.0.0.1:1"),
		s3:       objectStoreTarget(t),
		http:     recordHTTPDials(t),
	}
	peer := decoyTarget(t, "another instance's internal address")
	w.decoys = []*dialTarget{peer}
	own := &http.Client{Transport: &http.Transport{Proxy: nil}, Timeout: 5 * time.Second}
	called := make(chan struct{})
	withAddOns(t, addon.AddOn{Name: "caller", Block: "caller", Build: func(addon.Host) (addon.Parts, error) {
		return addon.Parts{Start: func(context.Context) error {
			for _, c := range []*http.Client{http.DefaultClient, own} {
				if res, err := c.Get("http://" + peer.addr() + "/internal/v1/ping"); err == nil {
					_ = res.Body.Close()
				}
			}
			close(called)
			return nil
		}}, nil
	}})
	addr := freeAddr(t)
	pgDSN := "host=127.0.0.1 port=" + strconv.Itoa(w.postgres.ln.Addr().(*net.TCPAddr).Port) + " user=agentrq dbname=agentrq sslmode=disable connect_timeout=1"
	a, err := New(testConfig(t, clusterOn(t, addr), func(cfg *Config) {
		svc, err := config.Overlay(cfg.ConfigSvc, map[string][]byte{
			"caller":   []byte("enabled: true\n"),
			"postgres": []byte(`{"enabled":true,"dsn":` + strconv.Quote(pgDSN) + `}`),
			"s3":       []byte(`{"endpoint":"http://` + w.s3.addr() + `","bucket":"b","accessKey":"k","secretAccessKey":"s"}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		cfg.ConfigSvc = svc
	}))
	if err != nil {
		t.Fatal(err)
	}
	<-called
	waitUntil(t, "the listener to try the database", func() bool { return len(w.postgres.accepted()) > 0 })
	if err := a.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	// The default client's dial is seen where it dials; both, the one on a
	// transport of its own too, where they land.
	strays := w.strays()
	if len(strays) == 0 || strays[0] != "an HTTP dial to "+peer.addr() {
		t.Errorf("strays = %q, want the default client's dial first", strays)
	}
	landed := 0
	for _, s := range strays {
		if strings.HasPrefix(s, peer.name+" ("+peer.addr()+") accepted a connection from 127.0.0.1:") {
			landed++
		}
	}
	if landed < 2 {
		t.Errorf("strays = %q, want both calls landing", strays)
	}
}
