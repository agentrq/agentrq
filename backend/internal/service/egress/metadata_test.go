// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package egress

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"testing"
)

// A cloud's metadata address is refused over IPv6 as over IPv4, private
// networks allowed or not; the ones beside it are private as any.
func TestMetadataAddressesAreOutOfReach(t *testing.T) {
	for _, allowPrivate := range []bool{false, true} {
		for ip, refused := range map[string]bool{
			"169.254.169.254":      true, // most clouds
			"169.254.170.2":        true, // AWS ECS
			"169.254.170.23":       true, // AWS EKS Pod Identity
			"fd00:ec2::254":        true, // AWS
			"fd00:ec2::23":         true,
			"fd20:ce::254":         true, // Google Cloud
			"fd00:c1::a9fe:a9fe":   true, // Oracle Cloud
			"fd00:42::42":          true, // Scaleway
			"fd00:a9fe:a9fe::1":    true, // Akamai (Linode)
			"fe80::a9fe:a9fe":      true, // OpenStack
			"100.100.100.200":      true, // Alibaba Cloud
			"168.63.129.16":        true, // Azure
			"::ffff:168.63.129.16": true,
			"64:ff9b::6464:64c8":   true, // Alibaba's over NAT64
			"2002:a83f:8110::1":    true, // Azure's over 6to4
			"fd00:ec2::1":          !allowPrivate,
			"100.100.100.201":      !allowPrivate,
			"168.63.129.17":        false,
		} {
			dialed := false
			d := &guardedDialer{
				allowPrivate: allowPrivate, own: noOwn,
				lookup: func(context.Context, string, string) ([]net.IP, error) { return []net.IP{net.ParseIP(ip)}, nil },
				proxy:  func(*http.Request) (*url.URL, error) { return nil, nil },
				dial:   func(context.Context, string, string) (net.Conn, error) { dialed = true; return nil, errDown },
			}
			if _, err := d.DialContext(context.Background(), "tcp", "receiver.example.com:443"); err == nil || dialed == refused {
				t.Errorf("%s, private allowed %v: dialed %v, %v", ip, allowPrivate, dialed, err)
			}
			if refused && !IsSpecialUseIP(net.ParseIP(ip)) {
				t.Errorf("%s is not of special use", ip)
			}
		}
	}
}
