// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package clusteraddr

import (
	"context"
	"net"
	"strings"
	"testing"
)

type testErr string

func (e testErr) Error() string { return string(e) }

const errUnreachable testErr = "network is unreachable"

// testConfig is the two addresses cluster mode completes, as its config
// names them.
type testConfig struct{ UpstreamAddr, InternalAddr string }

func (c *testConfig) settings() []Setting {
	return []Setting{
		{"cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR)", &c.UpstreamAddr},
		{"cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR)", &c.InternalAddr},
	}
}

func TestPortOnly(t *testing.T) {
	for addr, want := range map[string]bool{":8080": true, "10.0.0.5:8080": false, "": false, ":": false, "nonsense": false} {
		if PortOnly(addr) != want {
			t.Errorf("%q: %v", addr, !want)
		}
	}
}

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

func (r *routedDetector) detector() Detector {
	return Detector{
		Resolve: func(_ context.Context, host string) ([]string, error) {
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
		Dial: func(_ context.Context, network, address string) (net.Conn, error) {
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
			ip, hosts, err := r.detector().Detect(context.Background(), tc.dsn)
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
		{name: "no route", dsn: dsn, dialErr: errUnreachable, want: "no route to the Postgres host 10.0.0.9: network is unreachable"},
		{name: "a second address over loopback", dsn: "host=db.internal user=agentrq sslmode=disable", source: udpFrom("10.0.0.5"), sources: map[string]net.Addr{"127.0.0.1:5432": udpFrom("127.0.0.1")}, want: "over loopback (127.0.0.1)"},
		{name: "hosts reached from different addresses", dsn: "host=10.0.0.9,10.1.0.9 user=agentrq sslmode=disable", source: udpFrom("10.0.0.5"), sources: map[string]net.Addr{"10.1.0.9:5432": udpFrom("10.1.0.5")}, want: "leave from different addresses (10.0.0.5, and 10.1.0.5 for 10.1.0.9:5432)"},
		{name: "unreadable dsn", dsn: "postgres://agentrq:s3cret@%zz", want: "postgres.dsn cannot be parsed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &routedDetector{hosts: map[string][]string{
				"empty.internal": nil, "db.internal": {"10.0.0.9", "127.0.0.1"},
				"10.0.0.9": {"10.0.0.9"}, "10.1.0.9": {"10.1.0.9"},
			}, source: tc.source, sources: tc.sources, dialErr: tc.dialErr}
			ip, _, err := r.detector().Detect(context.Background(), tc.dsn)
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
func TestCompleteCompletesOnlyPortOnlyAddresses(t *testing.T) {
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
			cl := testConfig{UpstreamAddr: tc.upstream, InternalAddr: tc.internal}
			if err := r.detector().Complete(context.Background(), dsn, cl.settings()...); err != nil {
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
	cl := testConfig{UpstreamAddr: ":8080", InternalAddr: ":9090"}
	if err := r.detector().Complete(context.Background(), dsn, cl.settings()...); err != nil || cl.UpstreamAddr != "[fd00::5]:8080" || cl.InternalAddr != "[fd00::5]:9090" {
		t.Errorf("addrs = %s, %s, err = %v", cl.UpstreamAddr, cl.InternalAddr, err)
	}
}

// A failed detection names the port-only setting it was for, and says to
// set the full address.
func TestCompleteNamesTheSettingWhenDetectionFails(t *testing.T) {
	const dsn = "host=127.0.0.1 user=agentrq sslmode=disable"
	for _, tc := range []struct {
		upstream, internal, want string
	}{
		{upstream: ":8080", internal: ":9090", want: `cluster: cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR) names only a port (":8080")`},
		{upstream: "10.0.0.5:8080", internal: ":9090", want: `cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) names only a port (":9090")`},
	} {
		r := &routedDetector{source: udpFrom("127.0.0.1")}
		cl := testConfig{UpstreamAddr: tc.upstream, InternalAddr: tc.internal}
		err := r.detector().Complete(context.Background(), dsn, cl.settings()...)
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) || !strings.Contains(err.Error(), "over loopback") || !strings.HasSuffix(err.Error(), "set the full host:port") {
			t.Errorf("err = %v", err)
		}
	}
}

// The real detector finds a route: to a loopback Postgres it is loopback,
// and refused.
func TestTheRealDetectorRefusesALoopbackPostgres(t *testing.T) {
	_, _, err := New().Detect(context.Background(), "host=127.0.0.1 port=5432 user=agentrq sslmode=disable")
	if err == nil || !strings.Contains(err.Error(), "over loopback (127.0.0.1)") {
		t.Errorf("err = %v", err)
	}
}
