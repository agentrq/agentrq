// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
)

// fakeUDP is a connected UDP socket that only says its source address.
type fakeUDP struct {
	net.Conn
	local net.Addr
}

func (c fakeUDP) LocalAddr() net.Addr { return c.local }
func (fakeUDP) Close() error          { return nil }

// routedDetector resolves names from hosts and routes every dial from
// source, recording what it was asked.
type routedDetector struct {
	hosts    map[string][]net.IPAddr
	source   net.Addr
	dialErr  error
	resolved []string
	dialed   []string
}

func (r *routedDetector) detector() clusterAddrDetector {
	return clusterAddrDetector{
		resolve: func(_ context.Context, host string) ([]net.IPAddr, error) {
			r.resolved = append(r.resolved, host)
			addrs, ok := r.hosts[host]
			if !ok {
				return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
			}
			return addrs, nil
		},
		dial: func(_ context.Context, network, address string) (net.Conn, error) {
			r.dialed = append(r.dialed, network+" "+address)
			if r.dialErr != nil {
				return nil, r.dialErr
			}
			return fakeUDP{local: r.source}, nil
		},
	}
}

func udpFrom(ip string) net.Addr { return &net.UDPAddr{IP: net.ParseIP(ip), Port: 40000} }

func ipAddrs(ips ...string) []net.IPAddr {
	var out []net.IPAddr
	for _, ip := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(ip)})
	}
	return out
}

// The address is the source of the route to the first Postgres host, in
// either DSN form, a name resolved first.
func TestDetectReadsThePostgresHostFromTheDSN(t *testing.T) {
	t.Setenv("PGHOST", "")
	t.Setenv("PGPORT", "")
	for _, tc := range []struct {
		name, dsn            string
		host, resolved, dial string
	}{
		{name: "url", host: "db.internal", dsn: "postgres://agentrq:pw@db.internal:6543/agentrq?sslmode=disable", resolved: "db.internal", dial: "udp 10.0.0.9:6543"},
		{name: "key=value", host: "10.0.0.9", dsn: "host=10.0.0.9 port=5433 user=agentrq dbname=agentrq sslmode=disable", dial: "udp 10.0.0.9:5433"},
		{name: "key=value, a name", host: "db.internal", dsn: "host=db.internal user=agentrq sslmode=disable", resolved: "db.internal", dial: "udp 10.0.0.9:5432"},
		{name: "url, several hosts", host: "db.internal", dsn: "postgres://agentrq@db.internal:5432,db2.internal:5433/agentrq?sslmode=disable", resolved: "db.internal", dial: "udp 10.0.0.9:5432"},
		{name: "key=value, several hosts", host: "db.internal", dsn: "host=db.internal,db2.internal port=6000,6001 user=agentrq sslmode=disable", resolved: "db.internal", dial: "udp 10.0.0.9:6000"},
		{name: "ipv6", host: "fd00::9", dsn: "host=fd00::9 port=5432 user=agentrq sslmode=disable", dial: "udp [fd00::9]:5432"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &routedDetector{hosts: map[string][]net.IPAddr{"db.internal": ipAddrs("10.0.0.9", "10.0.0.10"), "db2.internal": ipAddrs("10.0.0.20")}, source: udpFrom("10.0.0.5")}
			ip, host, err := r.detector().detect(context.Background(), tc.dsn)
			if err != nil {
				t.Fatal(err)
			}
			if !ip.Equal(net.ParseIP("10.0.0.5")) {
				t.Errorf("ip = %s", ip)
			}
			if host != tc.host {
				t.Errorf("host = %q, want %q", host, tc.host)
			}
			if got := strings.Join(r.resolved, ","); got != tc.resolved {
				t.Errorf("resolved %q, want %q", got, tc.resolved)
			}
			if len(r.dialed) != 1 || r.dialed[0] != tc.dial {
				t.Errorf("dialed %q, want %q", r.dialed, tc.dial)
			}
		})
	}
}

// Every address that cannot be advertised, and every way to fail finding
// one, is refused.
func TestDetectRefusesWhatCannotBeAdvertised(t *testing.T) {
	t.Setenv("PGHOST", "")
	t.Setenv("PGPORT", "")
	const dsn = "host=10.0.0.9 user=agentrq sslmode=disable"
	for _, tc := range []struct {
		name, dsn string
		source    net.Addr
		dialErr   error
		want      string
	}{
		{name: "unix socket", dsn: "host=/var/run/postgresql user=agentrq", want: "unix socket /var/run/postgresql"},
		{name: "unix socket url", dsn: "postgres:///agentrq?host=/tmp", want: "unix socket /tmp"},
		{name: "loopback", dsn: dsn, source: udpFrom("127.0.0.1"), want: "over loopback (127.0.0.1)"},
		{name: "ipv6 loopback", dsn: dsn, source: udpFrom("::1"), want: "over loopback (::1)"},
		{name: "link-local", dsn: dsn, source: udpFrom("169.254.10.2"), want: "link-local address (169.254.10.2)"},
		{name: "ipv6 link-local", dsn: dsn, source: udpFrom("fe80::1"), want: "link-local address (fe80::1)"},
		{name: "unspecified", dsn: dsn, source: udpFrom("0.0.0.0"), want: "no source address (0.0.0.0)"},
		{name: "not ip", dsn: dsn, source: &net.UnixAddr{Name: "x", Net: "unix"}, want: "has no IP source address"},
		{name: "unresolvable", dsn: "host=nowhere.internal user=agentrq sslmode=disable", want: "the Postgres host nowhere.internal cannot be resolved"},
		{name: "no address", dsn: "host=empty.internal user=agentrq sslmode=disable", want: "cannot be resolved: no address"},
		{name: "no route", dsn: dsn, dialErr: errors.New("network is unreachable"), want: "no route to the Postgres host 10.0.0.9: network is unreachable"},
		{name: "unreadable dsn", dsn: "postgres://%zz", want: "postgres.dsn cannot be read"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &routedDetector{hosts: map[string][]net.IPAddr{"empty.internal": nil}, source: tc.source, dialErr: tc.dialErr}
			ip, _, err := r.detector().detect(context.Background(), tc.dsn)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ip = %v, err = %v, want %q", ip, err, tc.want)
			}
		})
	}
}

// A port alone becomes the detected address and that port, detected once;
// a full host:port is never touched.
func TestFillCompletesOnlyPortOnlyAddresses(t *testing.T) {
	const dsn = "host=10.0.0.9 user=agentrq sslmode=disable"
	for _, tc := range []struct {
		name                     string
		upstream, internal       string
		wantUpstream, wantIntern string
		dials                    int
	}{
		{name: "both full", upstream: "10.1.0.5:8080", internal: "10.1.0.5:9090", wantUpstream: "10.1.0.5:8080", wantIntern: "10.1.0.5:9090"},
		{name: "both port-only", upstream: ":8080", internal: ":9090", wantUpstream: "10.0.0.5:8080", wantIntern: "10.0.0.5:9090", dials: 1},
		{name: "upstream port-only", upstream: ":8080", internal: "10.1.0.5:9090", wantUpstream: "10.0.0.5:8080", wantIntern: "10.1.0.5:9090", dials: 1},
		{name: "internal port-only", upstream: "agentrq-1.lan:8080", internal: ":9090", wantUpstream: "agentrq-1.lan:8080", wantIntern: "10.0.0.5:9090", dials: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &routedDetector{source: udpFrom("10.0.0.5")}
			cl := ClusterConfig{UpstreamAddr: tc.upstream, InternalAddr: tc.internal}
			if err := r.detector().fill(context.Background(), &cl, dsn); err != nil {
				t.Fatal(err)
			}
			if cl.UpstreamAddr != tc.wantUpstream || cl.InternalAddr != tc.wantIntern {
				t.Errorf("addrs = %s, %s", cl.UpstreamAddr, cl.InternalAddr)
			}
			if len(r.dialed) != tc.dials {
				t.Errorf("dialed %q", r.dialed)
			}
		})
	}
	// An IPv6 address is bracketed.
	r := &routedDetector{source: udpFrom("fd00::5")}
	cl := ClusterConfig{UpstreamAddr: ":8080", InternalAddr: ":9090"}
	if err := r.detector().fill(context.Background(), &cl, dsn); err != nil || cl.UpstreamAddr != "[fd00::5]:8080" || cl.InternalAddr != "[fd00::5]:9090" {
		t.Errorf("addrs = %s, %s, err = %v", cl.UpstreamAddr, cl.InternalAddr, err)
	}
}

// A failed detection names the port-only setting it was for, and says to
// set the full address.
func TestFillNamesTheSettingWhenDetectionFails(t *testing.T) {
	const dsn = "host=127.0.0.1 user=agentrq sslmode=disable"
	for _, tc := range []struct {
		upstream, internal, want string
	}{
		{upstream: ":8080", internal: ":9090", want: `cluster: cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR) names only a port (":8080")`},
		{upstream: "10.0.0.5:8080", internal: ":9090", want: `cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) names only a port (":9090")`},
	} {
		r := &routedDetector{source: udpFrom("127.0.0.1")}
		cl := ClusterConfig{UpstreamAddr: tc.upstream, InternalAddr: tc.internal}
		err := r.detector().fill(context.Background(), &cl, dsn)
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) || !strings.Contains(err.Error(), "over loopback") || !strings.HasSuffix(err.Error(), "set the full host:port") {
			t.Errorf("err = %v", err)
		}
	}
}

// The real detector finds a route: to a loopback Postgres it is loopback,
// and refused.
func TestTheRealDetectorRefusesALoopbackPostgres(t *testing.T) {
	_, _, err := clusterAddrs.detect(context.Background(), "host=127.0.0.1 port=5432 user=agentrq sslmode=disable")
	if err == nil || !strings.Contains(err.Error(), "over loopback (127.0.0.1)") {
		t.Errorf("err = %v", err)
	}
}

// In cluster mode the instance id defaults from the node; one set wins;
// off, cluster.instanceId is not read.
func TestProcessInstanceID(t *testing.T) {
	t.Setenv("AGENTRQ_INSTANCE_ID", "")
	for _, tc := range []struct {
		cl   ClusterConfig
		want string
	}{
		{cl: ClusterConfig{Enabled: true}, want: "node-7"},
		{cl: ClusterConfig{Enabled: true, InstanceID: "  "}, want: "node-7"},
		{cl: ClusterConfig{Enabled: true, InstanceID: " agentrq-3 "}, want: "agentrq-3"},
		{cl: ClusterConfig{InstanceID: "agentrq-3"}, want: "node-7"},
	} {
		if got := processInstanceID(tc.cl, 7); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.cl, got, tc.want)
		}
	}
	t.Setenv("AGENTRQ_INSTANCE_ID", "from-env")
	if got := processInstanceID(ClusterConfig{}, 7); got != "from-env" {
		t.Errorf("off, with the env var: %q", got)
	}
}

// routeClusterAddrs makes New detect through d until the test ends.
func routeClusterAddrs(t *testing.T, d clusterAddrDetector) {
	t.Helper()
	was := clusterAddrs
	clusterAddrs = d
	t.Cleanup(func() { clusterAddrs = was })
}

// hostIP is an address of this machine that is neither loopback nor
// link-local, or a skip.
func hostIP(t *testing.T) net.IP {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skip(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			return n.IP
		}
	}
	t.Skip("this machine has no address but loopback")
	return nil
}

// Port-only addresses, end to end: the internal listener binds the detected
// address and that port, never every interface, and with no instance id
// set the instance is named after its node.
func TestClusterModeBindsTheDetectedAddress(t *testing.T) {
	ip := hostIP(t)
	routeClusterAddrs(t, (&routedDetector{source: &net.UDPAddr{IP: ip}}).detector())
	port := strings.TrimPrefix(freeAddr(t), "127.0.0.1:")
	t.Setenv("AGENTRQ_INSTANCE_ID", "")
	a := newTestApp(t, clusterOn(t, ":"+port), func(cfg *Config) {
		cfg.Cluster.UpstreamAddr = ":8080"
		cfg.Cluster.InstanceID = ""
	})
	want := net.JoinHostPort(ip.String(), port)
	if got := a.cluster.listener.Addr().String(); got != want {
		t.Fatalf("listens on %s, want %s", got, want)
	}
	if a.cluster.instanceID != "node-7" {
		t.Errorf("instance id = %q", a.cluster.instanceID)
	}
	if listening("127.0.0.1:" + port) {
		t.Errorf("127.0.0.1:%s answers: the listener is on every interface", port)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !listening(want) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	signer := clusterauth.New(clusterauth.Params{Secret: testClusterSecret, From: "proxy:0"})
	req, _ := http.NewRequest(http.MethodGet, "http://"+want+"/internal/v1/ping", nil)
	req.Header = signer.Sign(context.Background(), http.MethodGet, "/internal/v1/ping", "", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if body, _ := io.ReadAll(res.Body); string(body) != `{"instanceId":"node-7","protocol":"1"}` {
		t.Errorf("ping = %s", body)
	}
}

// A port-only address with Postgres on this host stops the start, naming
// the setting: the real route to it is loopback.
func TestClusterModeRefusesToDetectOverLoopback(t *testing.T) {
	_, err := New(testConfig(t, clusterOn(t, ":"+strings.TrimPrefix(freeAddr(t), "127.0.0.1:"))))
	if err == nil || !strings.HasPrefix(err.Error(), "cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) names only a port") || !strings.Contains(err.Error(), "loopback") {
		t.Errorf("err = %v", err)
	}
}

// failingDetector fails the test if anything detects.
func failingDetector(t *testing.T) clusterAddrDetector {
	return clusterAddrDetector{
		resolve: func(context.Context, string) ([]net.IPAddr, error) {
			t.Error("resolved a name with cluster mode off")
			return nil, errors.New("off")
		},
		dial: func(context.Context, string, string) (net.Conn, error) {
			t.Error("detected an address with cluster mode off")
			return nil, errors.New("off")
		},
	}
}

// The duplicate check's read failing stops the start.
func TestRefuseLiveTwinNamesAFailedRead(t *testing.T) {
	db, err := sql.Open("pgx", testUnreachableDSN)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	err = refuseLiveTwin(context.Background(), db, entity.ClusterMember{ID: "x1", UpstreamAddr: "x1:8080", InternalAddr: "x1:9090"}, time.Second)
	if err == nil || !strings.HasPrefix(err.Error(), "cluster: read the live instances: ") {
		t.Errorf("err = %v", err)
	}
}

// Cluster mode off: port-only addresses and no instance id are no matter,
// nothing is detected, and the process keeps its old id.
func TestClusterModeOffDetectsNothing(t *testing.T) {
	routeClusterAddrs(t, failingDetector(t))
	t.Setenv("AGENTRQ_INSTANCE_ID", "")
	a := newTestApp(t, func(cfg *Config) {
		cfg.Cluster = ClusterConfig{InternalAddr: ":9090", UpstreamAddr: ":8080", InstanceID: "ignored"}
	})
	if a.cluster != nil {
		t.Fatal("cluster mode off built the cluster node")
	}
}
