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
// address the kernel picks to reach the Postgres hosts, which every instance
// and the cluster proxy share a network with.
type clusterAddrDetector struct {
	// resolve looks a host up; nil is the driver's own lookup, from the
	// parsed DSN, so the addresses are the ones it dials.
	resolve func(ctx context.Context, host string) ([]string, error)
	// dial connects a UDP socket, which sends nothing: it only picks the
	// route, and so the source address.
	dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// clusterAddrs is the detector New uses; a var so a test can route it.
var clusterAddrs = clusterAddrDetector{dial: (&net.Dialer{}).DialContext}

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
			detected, hosts, err := d.detect(ctx, dsn)
			if err != nil {
				return fmt.Errorf("cluster: %s names only a port (%q), and this instance's address could not be detected: %w; set the full host:port", s.name, *s.addr, err)
			}
			ip = detected
			zlog.Info().Str("address", ip.String()).Str("from", "the routes to the Postgres hosts "+hosts).Msg("[cluster] detected this instance's address")
		}
		_, port, _ := net.SplitHostPort(*s.addr)
		*s.addr = net.JoinHostPort(ip.String(), port)
	}
	return nil
}

// detect returns the source address of the routes to every address the
// Postgres driver may dial for dsn, in its order (each host, then each of
// its addresses), and those hosts. The driver falls over from one to the
// next, so they must all leave from the one address advertised.
func (d clusterAddrDetector) detect(ctx context.Context, dsn string) (net.IP, string, error) {
	pc, err := pgconn.ParseConfig(dsn)
	if err != nil {
		// Not wrapped: the parser's error may quote the DSN, password and all.
		return nil, "", errors.New("postgres.dsn cannot be parsed")
	}
	resolve := d.resolve
	if resolve == nil {
		resolve = pc.LookupFunc
	}
	hosts := append([]*pgconn.FallbackConfig{{Host: pc.Host, Port: pc.Port}}, pc.Fallbacks...)
	var (
		ip    net.IP
		names []string
		seen  = map[string]bool{}
	)
	for _, h := range hosts {
		port := strconv.Itoa(int(h.Port))
		if seen[net.JoinHostPort(h.Host, port)] {
			// The driver tries a host twice for sslmode=prefer.
			continue
		}
		seen[net.JoinHostPort(h.Host, port)] = true
		names = append(names, h.Host)
		if strings.HasPrefix(h.Host, "/") {
			return nil, h.Host, fmt.Errorf("postgres.dsn reaches Postgres over the unix socket %s, which has no network route", h.Host)
		}
		addrs, err := resolve(ctx, h.Host)
		if err == nil && len(addrs) == 0 {
			err = errors.New("no address")
		}
		if err != nil {
			return nil, h.Host, fmt.Errorf("the Postgres host %s cannot be resolved: %w", h.Host, err)
		}
		for _, a := range addrs {
			target := net.JoinHostPort(a, port)
			if _, _, err := net.SplitHostPort(a); err == nil {
				// A lookup may name the port too, which the driver then uses.
				target = a
			}
			src, err := d.source(ctx, h.Host, target)
			switch {
			case err != nil:
				return nil, h.Host, err
			case ip == nil:
				ip = src
			case !ip.Equal(src):
				return nil, h.Host, fmt.Errorf("the Postgres addresses the driver may dial leave from different addresses (%s, and %s for %s): the cluster proxy needs one", ip, src, target)
			}
		}
	}
	return ip, strings.Join(names, ", "), nil
}

// source is the address the route to target, an address of the Postgres
// host host, leaves from, refused when the cluster proxy cannot reach it.
func (d clusterAddrDetector) source(ctx context.Context, host, target string) (net.IP, error) {
	conn, err := d.dial(ctx, "udp", target)
	if err != nil {
		return nil, fmt.Errorf("no route to the Postgres host %s: %w", host, err)
	}
	defer func() { _ = conn.Close() }()
	local, _ := conn.LocalAddr().(*net.UDPAddr)
	switch {
	case local == nil:
		return nil, fmt.Errorf("the route to the Postgres host %s has no IP source address", host)
	case local.IP.IsLoopback():
		return nil, fmt.Errorf("the route to the Postgres host %s is over loopback (%s), which the cluster proxy cannot reach", host, local.IP)
	case local.IP.IsUnspecified():
		return nil, fmt.Errorf("the route to the Postgres host %s has no source address (%s)", host, local.IP)
	case local.IP.IsLinkLocalUnicast():
		return nil, fmt.Errorf("the route to the Postgres host %s leaves from a link-local address (%s), which the cluster proxy cannot reach", host, local.IP)
	}
	return local.IP, nil
}

// processInstanceID names this process to the cluster, paired machines and
// site tools alike: in cluster mode cluster.instanceId when set, else
// instanceID's, from the node, which in cluster mode is held in the database,
// leased or configured, so no two live instances share it.
func processInstanceID(cl ClusterConfig, idgenNode uint16) string {
	if id := strings.TrimSpace(cl.InstanceID); cl.Enabled && id != "" {
		return id
	}
	return instanceID(idgenNode)
}
