// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	zlog "github.com/rs/zerolog/log"
)

// clusterAddrDetector finds the address an instance advertises when
// cluster.upstreamAddr or cluster.internalAddr names only a port: the source
// address the kernel picks to reach the Postgres host, which every instance
// and the cluster proxy share a network with.
type clusterAddrDetector struct {
	resolve func(ctx context.Context, host string) ([]net.IPAddr, error)
	// dial connects a UDP socket, which sends nothing: it only picks the
	// route, and so the source address.
	dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// clusterAddrs is the detector New uses; a var so a test can route it.
var clusterAddrs = clusterAddrDetector{resolve: net.DefaultResolver.LookupIPAddr, dial: (&net.Dialer{}).DialContext}

// portOnly reports whether addr is ":port", which asks for detection.
func portOnly(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	return err == nil && host == "" && port != ""
}

// fill puts the detected address in front of each port-only address in cl,
// detecting it once, from dsn. A full host:port is left as it is.
func (d clusterAddrDetector) fill(ctx context.Context, cl *ClusterConfig, dsn string) error {
	var ip net.IP
	for _, s := range []struct {
		name string
		addr *string
	}{
		{"cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR)", &cl.UpstreamAddr},
		{"cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR)", &cl.InternalAddr},
	} {
		if !portOnly(*s.addr) {
			continue
		}
		if ip == nil {
			detected, host, err := d.detect(ctx, dsn)
			if err != nil {
				return fmt.Errorf("cluster: %s names only a port (%q), and this instance's address could not be detected: %w; set the full host:port", s.name, *s.addr, err)
			}
			ip = detected
			zlog.Info().Str("address", ip.String()).Str("from", "the route to the Postgres host "+host).Msg("[cluster] detected this instance's address")
		}
		_, port, _ := net.SplitHostPort(*s.addr)
		*s.addr = net.JoinHostPort(ip.String(), port)
	}
	return nil
}

// detect returns the source address of the route to the first Postgres host
// dsn names, and that host.
func (d clusterAddrDetector) detect(ctx context.Context, dsn string) (net.IP, string, error) {
	pc, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return nil, "", fmt.Errorf("postgres.dsn cannot be read: %w", err)
	}
	host := pc.Host
	if strings.HasPrefix(host, "/") {
		return nil, host, fmt.Errorf("postgres.dsn reaches Postgres over the unix socket %s, which has no network route", host)
	}
	ip := net.ParseIP(host)
	if ip == nil {
		addrs, err := d.resolve(ctx, host)
		if err == nil && len(addrs) == 0 {
			err = errors.New("no address")
		}
		if err != nil {
			return nil, host, fmt.Errorf("the Postgres host %s cannot be resolved: %w", host, err)
		}
		ip = addrs[0].IP
	}
	conn, err := d.dial(ctx, "udp", net.JoinHostPort(ip.String(), strconv.Itoa(int(pc.Port))))
	if err != nil {
		return nil, host, fmt.Errorf("no route to the Postgres host %s: %w", host, err)
	}
	defer func() { _ = conn.Close() }()
	local, _ := conn.LocalAddr().(*net.UDPAddr)
	switch {
	case local == nil:
		return nil, host, fmt.Errorf("the route to the Postgres host %s has no IP source address", host)
	case local.IP.IsLoopback():
		return nil, host, fmt.Errorf("the route to the Postgres host %s is over loopback (%s), which the cluster proxy cannot reach", host, local.IP)
	case local.IP.IsUnspecified():
		return nil, host, fmt.Errorf("the route to the Postgres host %s has no source address (%s)", host, local.IP)
	case local.IP.IsLinkLocalUnicast():
		return nil, host, fmt.Errorf("the route to the Postgres host %s leaves from a link-local address (%s), which the cluster proxy cannot reach", host, local.IP)
	}
	return local.IP, host, nil
}

// processInstanceID names this process to the cluster, paired machines and
// site tools alike: in cluster mode cluster.instanceId when set, else
// instanceID's, from the node, which cluster mode demands be set and differ
// on every instance.
func processInstanceID(cl ClusterConfig, idgenNode uint16) string {
	if id := strings.TrimSpace(cl.InstanceID); cl.Enabled && id != "" {
		return id
	}
	return instanceID(idgenNode)
}
