// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package clusteraddr finds the address a cluster instance advertises when
// its upstream or internal address names only a port: the source address
// the kernel picks to reach the Postgres hosts, which every instance and the
// cluster proxy share a network with. It owns the refusals of an address the
// cluster proxy could not reach: loopback, link-local, unspecified, or hosts
// reached from more than one address.
package clusteraddr

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	zlog "github.com/rs/zerolog/log"
)

type err string

func (e err) Error() string { return string(e) }

const (
	// ErrDSNUnparsable is a DSN the driver cannot read. The parser's own
	// error is never wrapped: it may quote the DSN, password and all.
	ErrDSNUnparsable err = "postgres.dsn cannot be parsed"
	// ErrNoAddress is a Postgres host that resolves to nothing.
	ErrNoAddress err = "no address"
	// ErrUndetected is a port-only address whose host could not be
	// detected; the setting comes before it, why after.
	ErrUndetected err = "and this instance's address could not be detected"
	// The refusals, each after the host or the route it names.
	ErrUnixSocket     err = "which has no network route"
	ErrUnresolvable   err = "cannot be resolved"
	ErrSeveralSources err = "the Postgres addresses the driver may dial leave from different addresses"
	ErrNoRoute        err = "no route to the Postgres host"
	ErrNoIPSource     err = "has no IP source address"
	ErrLoopback       err = "is over loopback"
	ErrUnspecified    err = "has no source address"
	ErrLinkLocal      err = "leaves from a link-local address"
)

// Detector detects the address. Its zero value is unusable: Dial is
// required.
type Detector struct {
	// Resolve looks a host up; nil is the driver's own lookup, from the
	// parsed DSN, so the addresses are the ones it dials.
	Resolve func(ctx context.Context, host string) ([]string, error)
	// Dial connects a UDP socket, which sends nothing: it only picks the
	// route, and so the source address.
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// New is the detector of the real network.
func New() Detector {
	return Detector{Dial: (&net.Dialer{}).DialContext}
}

// Setting is an address to complete, and the name an operator sets it by,
// for the error.
type Setting struct {
	Name string
	Addr *string
}

// PortOnly reports whether addr is ":port", which asks for detection.
func PortOnly(addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	return err == nil && host == "" && port != ""
}

// Complete puts the detected address in front of each port-only setting,
// detecting it once, from dsn. A full host:port is left as it is.
func (d Detector) Complete(ctx context.Context, dsn string, settings ...Setting) error {
	var ip net.IP
	for _, s := range settings {
		if !PortOnly(*s.Addr) {
			continue
		}
		if ip == nil {
			detected, hosts, err := d.Detect(ctx, dsn)
			if err != nil {
				return fmt.Errorf("cluster: %s names only a port (%q), %w: %w; set the full host:port", s.Name, *s.Addr, ErrUndetected, err)
			}
			ip = detected
			zlog.Info().Str("address", ip.String()).Str("from", "the routes to the Postgres hosts "+hosts).Msg("[cluster] detected this instance's address")
		}
		_, port, _ := net.SplitHostPort(*s.Addr)
		*s.Addr = net.JoinHostPort(ip.String(), port)
	}
	return nil
}

// Detect returns the source address of the routes to every address the
// Postgres driver may dial for dsn, in its order (each host, then each of
// its addresses), and those hosts. The driver falls over from one to the
// next, so they must all leave from the one address advertised.
func (d Detector) Detect(ctx context.Context, dsn string) (net.IP, string, error) {
	pc, err := pgconn.ParseConfig(dsn)
	if err != nil {
		return nil, "", ErrDSNUnparsable
	}
	resolve := d.Resolve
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
			return nil, h.Host, fmt.Errorf("postgres.dsn reaches Postgres over the unix socket %s, %w", h.Host, ErrUnixSocket)
		}
		addrs, err := resolve(ctx, h.Host)
		if err == nil && len(addrs) == 0 {
			err = ErrNoAddress
		}
		if err != nil {
			return nil, h.Host, fmt.Errorf("the Postgres host %s %w: %w", h.Host, ErrUnresolvable, err)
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
				return nil, h.Host, fmt.Errorf("%w (%s, and %s for %s): the cluster proxy needs one", ErrSeveralSources, ip, src, target)
			}
		}
	}
	return ip, strings.Join(names, ", "), nil
}

// source is the address the route to target, an address of the Postgres
// host host, leaves from, refused when the cluster proxy cannot reach it.
func (d Detector) source(ctx context.Context, host, target string) (net.IP, error) {
	conn, err := d.Dial(ctx, "udp", target)
	if err != nil {
		return nil, fmt.Errorf("%w %s: %w", ErrNoRoute, host, err)
	}
	defer func() { _ = conn.Close() }()
	local, _ := conn.LocalAddr().(*net.UDPAddr)
	switch {
	case local == nil:
		return nil, fmt.Errorf("the route to the Postgres host %s %w", host, ErrNoIPSource)
	case local.IP.IsLoopback():
		return nil, fmt.Errorf("the route to the Postgres host %s %w (%s), which the cluster proxy cannot reach", host, ErrLoopback, local.IP)
	case local.IP.IsUnspecified():
		return nil, fmt.Errorf("the route to the Postgres host %s %w (%s)", host, ErrUnspecified, local.IP)
	case local.IP.IsLinkLocalUnicast():
		return nil, fmt.Errorf("the route to the Postgres host %s %w (%s), which the cluster proxy cannot reach", host, ErrLinkLocal, local.IP)
	}
	return local.IP, nil
}
