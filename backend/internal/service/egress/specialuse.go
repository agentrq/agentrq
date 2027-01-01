// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"net"
	"slices"
)

// blockedIPNets are the RFC 6890 special-use ranges that Go's own IP
// predicates do not already cover. They matter here because a URL the
// server fetches may be supplied by a caller: without this filter, it is a
// primitive for reaching infrastructure that is only
// addressable from the server.
//
// 64:ff9b::/96 is the significant one — NAT64 embeds an arbitrary IPv4
// address in the low 32 bits, so without it a v6 literal can still reach
// 127.0.0.1 or a private range.
var blockedIPNets = func() []*net.IPNet {
	cidrs := []string{
		"0.0.0.0/8",       // RFC 6890 "this network"
		"100.64.0.0/10",   // RFC 6598 shared address space (CGNAT, some cluster networks)
		"192.0.0.0/24",    // RFC 6890 IETF protocol assignments
		"192.0.2.0/24",    // TEST-NET-1
		"198.18.0.0/15",   // RFC 2544 benchmarking
		"198.51.100.0/24", // TEST-NET-2
		"203.0.113.0/24",  // TEST-NET-3
		"240.0.0.0/4",     // reserved for future use
		"64:ff9b::/96",    // RFC 6052 NAT64 — embeds an arbitrary IPv4 address
		"64:ff9b:1::/48",  // RFC 8215 NAT64 of a network's own — likewise
		"2001::/32",       // Teredo — likewise
		"::/96",           // IPv4-compatible, deprecated — likewise
		"fec0::/10",       // site-local, deprecated: a private network
		"2002::/16",       // 6to4 — likewise wraps an IPv4 address
		"100::/64",        // RFC 6666 discard-only
	}
	nets := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		if _, n, err := net.ParseCIDR(cidr); err == nil {
			nets = append(nets, n)
		}
	}
	return nets
}()

// metadataIPs are where clouds give an instance its metadata, credentials
// included, other than the link-local addresses most use.
var metadataIPs = []net.IP{
	net.ParseIP("fd00:ec2::254"),      // AWS, instance metadata
	net.ParseIP("fd00:ec2::23"),       // AWS, EKS Pod Identity
	net.ParseIP("fd20:ce::254"),       // Google Cloud
	net.ParseIP("fd00:c1::a9fe:a9fe"), // Oracle Cloud
	net.ParseIP("fd00:42::42"),        // Scaleway
	net.ParseIP("fd00:a9fe:a9fe::1"),  // Akamai (Linode)
	net.ParseIP("100.100.100.200"),    // Alibaba Cloud
	net.ParseIP("168.63.129.16"),      // Azure, the platform's own; a public address
}

func isMetadata(ip net.IP) bool { return slices.ContainsFunc(metadataIPs, ip.Equal) }

// IsSpecialUseIP reports whether ip falls in an RFC 6890 special-use range:
// one a server must not connect to for an address a caller supplied. A cloud's
// metadata address counts as one.
// IPv4-mapped IPv6 addresses are normalized first, so ::ffff:127.0.0.1 is
// rejected for the same reason 127.0.0.1 is.
func IsSpecialUseIP(ip net.IP) bool {
	if ip == nil {
		return true // unparseable: fail closed
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	if ip.Equal(net.IPv4bcast) || isMetadata(ip) {
		return true
	}
	for _, n := range blockedIPNets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}
