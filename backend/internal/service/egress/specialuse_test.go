// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"net"
	"testing"
)

func TestIsSpecialUseIP(t *testing.T) {
	if !IsSpecialUseIP(nil) {
		t.Error("nil: an address that did not parse must fail closed")
	}
	for addr, want := range map[string]bool{
		"127.0.0.1":            true, // loopback
		"::1":                  true,
		"10.1.2.3":             true, // private
		"172.16.0.1":           true,
		"192.168.1.1":          true,
		"fd00::1":              true,
		"169.254.169.254":      true, // link-local, the cloud metadata address
		"fe80::1":              true,
		"224.0.0.1":            true, // multicast
		"ff02::1":              true,
		"ff01::1":              true, // interface-local multicast
		"239.1.2.3":            true,
		"0.0.0.0":              true, // unspecified
		"0.0.0.1":              true, // "this network"
		"::":                   true,
		"255.255.255.255":      true, // broadcast
		"100.64.0.1":           true, // CGNAT
		"100.127.255.254":      true,
		"192.0.2.1":            true, // TEST-NET-1
		"198.18.0.1":           true,
		"240.0.0.1":            true,
		"64:ff9b::7f00:1":      true, // NAT64 of 127.0.0.1
		"64:ff9b:1::a00:1":     true, // NAT64 of a network's own
		"2002:7f00:1::":        true, // 6to4
		"2001:0:a00:1::":       true, // Teredo
		"::a00:1":              true, // IPv4-compatible
		"fec0::1":              true, // site-local
		"100::1":               true, // discard-only
		"::ffff:127.0.0.1":     true, // v4-mapped loopback
		"::ffff:10.0.0.1":      true,
		"8.8.8.8":              false,
		"1.1.1.1":              false,
		"100.128.0.1":          false, // just past CGNAT
		"2606:4700:4700::1111": false,
		"2001:4860:4860::8888": false, // just past Teredo
		"::ffff:8.8.8.8":       false,
	} {
		ip := net.ParseIP(addr)
		if ip == nil {
			t.Fatalf("%s does not parse", addr)
		}
		if got := IsSpecialUseIP(ip); got != want {
			t.Errorf("IsSpecialUseIP(%s) = %v, want %v", addr, got, want)
		}
	}
}
