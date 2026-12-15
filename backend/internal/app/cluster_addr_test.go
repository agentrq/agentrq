// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/clusteraddr"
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

func (r *routedDetector) detector() clusteraddr.Detector {
	return clusteraddr.Detector{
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
func routeClusterAddrs(t *testing.T, d clusteraddr.Detector) {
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

// errOff is what the failing detector answers.
const errOff testErr = "off"

// failingDetector fails the test if anything detects.
func failingDetector(t *testing.T) clusteraddr.Detector {
	return clusteraddr.Detector{
		Resolve: func(context.Context, string) ([]string, error) {
			t.Error("resolved a name with cluster mode off")
			return nil, errOff
		},
		Dial: func(context.Context, string, string) (net.Conn, error) {
			t.Error("detected an address with cluster mode off")
			return nil, errOff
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
