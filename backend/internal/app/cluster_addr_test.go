// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/eventbus"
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
	hosts  map[string][]string
	source net.Addr
	// sources routes some addresses from elsewhere than source.
	sources map[string]net.Addr
	dialErr error
	dialed  []string
}

func (r *routedDetector) detector() clusterAddrDetector {
	return clusterAddrDetector{
		resolve: func(_ context.Context, host string) ([]string, error) {
			addrs, ok := r.hosts[host]
			if !ok && net.ParseIP(host) != nil {
				// An address resolves to itself, as with the real lookup.
				return []string{host}, nil
			}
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
			if src, ok := r.sources[address]; ok {
				return fakeUDP{local: src}, nil
			}
			return fakeUDP{local: r.source}, nil
		},
	}
}

func udpFrom(ip string) net.Addr { return &net.UDPAddr{IP: net.ParseIP(ip), Port: 40000} }

// The address is the source of the routes to every address the driver may
// dial, in its order: each host of the DSN, in either form or from PGHOST
// and PGPORT, then each address a name resolves to.
func TestDetectDialsWhatTheDriverDials(t *testing.T) {
	for _, tc := range []struct {
		name, dsn, pghost, pgport string
		hosts, dial               string
	}{
		{name: "url", dsn: "postgres://agentrq:pw@db.internal:6543/agentrq?sslmode=disable", hosts: "db.internal", dial: "udp 10.0.0.9:6543,udp 10.0.0.10:6543"},
		{name: "key=value", dsn: "host=10.0.0.9 port=5433 user=agentrq dbname=agentrq sslmode=disable", hosts: "10.0.0.9", dial: "udp 10.0.0.9:5433"},
		{name: "key=value, a name", dsn: "host=db.internal user=agentrq sslmode=disable", hosts: "db.internal", dial: "udp 10.0.0.9:5432,udp 10.0.0.10:5432"},
		{name: "url, several hosts", dsn: "postgres://agentrq@db.internal:5432,db2.internal:5433/agentrq?sslmode=disable", hosts: "db.internal, db2.internal", dial: "udp 10.0.0.9:5432,udp 10.0.0.10:5432,udp 10.0.0.20:5433"},
		{name: "key=value, several hosts", dsn: "host=db.internal,db2.internal port=6000,6001 user=agentrq sslmode=disable", hosts: "db.internal, db2.internal", dial: "udp 10.0.0.9:6000,udp 10.0.0.10:6000,udp 10.0.0.20:6001"},
		{name: "sslmode=prefer tries a host twice, dialed once", dsn: "host=10.0.0.9 user=agentrq", hosts: "10.0.0.9", dial: "udp 10.0.0.9:5432"},
		{name: "ipv6", dsn: "host=fd00::9 port=5432 user=agentrq sslmode=disable", hosts: "fd00::9", dial: "udp [fd00::9]:5432"},
		{name: "ipv6 url", dsn: "postgres://agentrq@[fd00::9]:5432/agentrq?sslmode=disable", hosts: "fd00::9", dial: "udp [fd00::9]:5432"},
		{name: "PGHOST and PGPORT", dsn: "user=agentrq sslmode=disable", pghost: "db2.internal", pgport: "7000", hosts: "db2.internal", dial: "udp 10.0.0.20:7000"},
		{name: "the DSN wins over PGHOST", dsn: "host=10.0.0.9 user=agentrq sslmode=disable", pghost: "db2.internal", pgport: "7000", hosts: "10.0.0.9", dial: "udp 10.0.0.9:7000"},
		{name: "a lookup naming the port", dsn: "host=srv.internal user=agentrq sslmode=disable", hosts: "srv.internal", dial: "udp 10.0.0.30:6432"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PGHOST", tc.pghost)
			t.Setenv("PGPORT", tc.pgport)
			r := &routedDetector{hosts: map[string][]string{
				"db.internal": {"10.0.0.9", "10.0.0.10"}, "db2.internal": {"10.0.0.20"},
				"10.0.0.9": {"10.0.0.9"}, "fd00::9": {"fd00::9"}, "srv.internal": {"10.0.0.30:6432"},
			}, source: udpFrom("10.0.0.5")}
			ip, hosts, err := r.detector().detect(context.Background(), tc.dsn)
			if err != nil {
				t.Fatal(err)
			}
			if !ip.Equal(net.ParseIP("10.0.0.5")) {
				t.Errorf("ip = %s", ip)
			}
			if hosts != tc.hosts {
				t.Errorf("hosts = %q, want %q", hosts, tc.hosts)
			}
			if got := strings.Join(r.dialed, ","); got != tc.dial {
				t.Errorf("dialed %q, want %q", got, tc.dial)
			}
		})
	}
}

// Every address that cannot be advertised, and every way to fail finding
// one, is refused, for any address the driver may dial and not only the
// first.
func TestDetectRefusesWhatCannotBeAdvertised(t *testing.T) {
	t.Setenv("PGHOST", "")
	t.Setenv("PGPORT", "")
	const dsn = "host=10.0.0.9 user=agentrq sslmode=disable"
	for _, tc := range []struct {
		name, dsn string
		source    net.Addr
		sources   map[string]net.Addr
		dialErr   error
		want      string
	}{
		{name: "unix socket", dsn: "host=/var/run/postgresql user=agentrq", want: "unix socket /var/run/postgresql"},
		{name: "unix socket url", dsn: "postgres:///agentrq?host=/tmp", want: "unix socket /tmp"},
		{name: "a unix socket after a host", dsn: "host=10.0.0.9,/var/run/postgresql user=agentrq sslmode=disable", source: udpFrom("10.0.0.5"), want: "unix socket /var/run/postgresql"},
		{name: "loopback", dsn: dsn, source: udpFrom("127.0.0.1"), want: "over loopback (127.0.0.1)"},
		{name: "ipv6 loopback", dsn: dsn, source: udpFrom("::1"), want: "over loopback (::1)"},
		{name: "link-local", dsn: dsn, source: udpFrom("169.254.10.2"), want: "link-local address (169.254.10.2)"},
		{name: "ipv6 link-local", dsn: dsn, source: udpFrom("fe80::1"), want: "link-local address (fe80::1)"},
		{name: "unspecified", dsn: dsn, source: udpFrom("0.0.0.0"), want: "no source address (0.0.0.0)"},
		{name: "not ip", dsn: dsn, source: &net.UnixAddr{Name: "x", Net: "unix"}, want: "has no IP source address"},
		{name: "unresolvable", dsn: "host=nowhere.internal user=agentrq sslmode=disable", want: "the Postgres host nowhere.internal cannot be resolved"},
		{name: "a second host unresolvable", dsn: "host=10.0.0.9,nowhere.internal user=agentrq sslmode=disable", source: udpFrom("10.0.0.5"), want: "the Postgres host nowhere.internal cannot be resolved"},
		{name: "no address", dsn: "host=empty.internal user=agentrq sslmode=disable", want: "cannot be resolved: no address"},
		{name: "no route", dsn: dsn, dialErr: errors.New("network is unreachable"), want: "no route to the Postgres host 10.0.0.9: network is unreachable"},
		{name: "a second address over loopback", dsn: "host=db.internal user=agentrq sslmode=disable", source: udpFrom("10.0.0.5"), sources: map[string]net.Addr{"127.0.0.1:5432": udpFrom("127.0.0.1")}, want: "over loopback (127.0.0.1)"},
		{name: "hosts reached from different addresses", dsn: "host=10.0.0.9,10.1.0.9 user=agentrq sslmode=disable", source: udpFrom("10.0.0.5"), sources: map[string]net.Addr{"10.1.0.9:5432": udpFrom("10.1.0.5")}, want: "leave from different addresses (10.0.0.5, and 10.1.0.5 for 10.1.0.9:5432)"},
		{name: "unreadable dsn", dsn: "postgres://agentrq:s3cret@%zz", want: "postgres.dsn cannot be parsed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &routedDetector{hosts: map[string][]string{
				"empty.internal": nil, "db.internal": {"10.0.0.9", "127.0.0.1"},
				"10.0.0.9": {"10.0.0.9"}, "10.1.0.9": {"10.1.0.9"},
			}, source: tc.source, sources: tc.sources, dialErr: tc.dialErr}
			ip, _, err := r.detector().detect(context.Background(), tc.dsn)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ip = %v, err = %v, want %q", ip, err, tc.want)
			}
			if strings.Contains(err.Error(), "s3cret") {
				t.Errorf("the error shows the password: %v", err)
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

// In cluster mode the instance id defaults from the node, and one set wins.
func TestProcessInstanceID(t *testing.T) {
	t.Setenv("AGENTRQ_INSTANCE_ID", "")
	for _, tc := range []struct {
		cl   ClusterConfig
		want string
	}{
		{cl: ClusterConfig{Enabled: true}, want: "node-7"},
		{cl: ClusterConfig{Enabled: true, InstanceID: "  "}, want: "node-7"},
		{cl: ClusterConfig{Enabled: true, InstanceID: " agentrq-3 "}, want: "agentrq-3"},
	} {
		if got := processInstanceID(tc.cl, 7); got != tc.want {
			t.Errorf("%+v: %q, want %q", tc.cl, got, tc.want)
		}
	}
}

// Cluster mode off, the id paired machines and site tools read is exactly
// what it was, instanceID(node), for every AGENTRQ_INSTANCE_ID and node:
// the env var when set, else node-<node>; cluster.instanceId is not read.
func TestProcessInstanceIDOffIsUnchanged(t *testing.T) {
	for _, env := range []string{"", "  ", "from-env", " padded "} {
		for _, node := range []uint16{0, 1, 7, 1023} {
			for _, set := range []string{"", "agentrq-3"} {
				t.Setenv("AGENTRQ_INSTANCE_ID", env)
				want := fmt.Sprintf("node-%d", node)
				if v := strings.TrimSpace(env); v != "" {
					want = v
				}
				cl := ClusterConfig{InstanceID: set, InternalAddr: ":9090", UpstreamAddr: ":8080"}
				if got := processInstanceID(cl, node); got != want || got != instanceID(node) {
					t.Errorf("env %q, node %d, instanceId %q: %q, want %q", env, node, set, got, want)
				}
			}
		}
	}
}

// The internal listener refuses a port alone rather than bind every
// interface, should one ever reach it.
func TestTheInternalListenerNeverBindsEveryInterface(t *testing.T) {
	for _, addr := range []string{":0", ":9090"} {
		n, err := newClusterNode(clusterBlock(addr), testClients(t), clusterHeld{}, newClusterMetrics(nil), nil, eventbus.New(), unreachableStore)
		if err == nil {
			_ = n.listener.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "the internal listener never binds every interface") {
			t.Errorf("%s: %v", addr, err)
		}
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
		resolve: func(context.Context, string) ([]string, error) {
			t.Error("resolved a name with cluster mode off")
			return nil, errors.New("off")
		},
		dial: func(context.Context, string, string) (net.Conn, error) {
			t.Error("detected an address with cluster mode off")
			return nil, errors.New("off")
		},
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
