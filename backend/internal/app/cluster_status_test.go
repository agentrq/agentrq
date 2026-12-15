// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// Secrets with no word in them, so no field name can match a part of one.
const (
	testStatusSecret         = "Zq8vX3kPw7mR2nT9bY4cJ6hL1dF5gK0s"
	testStatusSecretPrevious = "Qe5uB8xN3jW6zV1aM9oI4yU7tE2rS0pD"
)

// Cluster mode off: the admin's cluster view has no route.
func TestAdminClusterIsNotFoundWhenOff(t *testing.T) {
	a := newTestApp(t, func(cfg *Config) {
		cfg.Auth.RootAccessToken = testRootToken
	})
	if code, body := adminGet(t, a, "/admin/v1/cluster"); code != http.StatusNotFound || !strings.Contains(body, "Not Found") {
		t.Fatalf("off = %d %s", code, body)
	}
}

// adminCluster is the view as the page reads it.
type adminCluster struct {
	Self struct {
		InstanceID, UpstreamAddr, InternalAddr, StartedAt string
		Node                                              *struct {
			Number uint16
			Pinned bool
		}
	}
	Now       string
	Instances []struct {
		ID, UpstreamAddr, LastSeen string
		Draining, Self             bool
	}
	Settings map[string]json.RawMessage
}

// Cluster mode on: the view is this instance and the settings in effect,
// and of the secrets says only that each is set: no value, length or mask.
func TestAdminClusterShowsNoSecret(t *testing.T) {
	before := time.Now()
	a := newTestApp(t, clusterOn(t, freeAddr(t)), func(cfg *Config) {
		cfg.Auth.RootAccessToken = testRootToken
		cfg.Cluster.Secret = testStatusSecret
		cfg.Cluster.SecretPrevious = testStatusSecretPrevious
		cfg.Network.TrustedProxies = "127.0.0.1, 10.0.0.0/8"
	})
	code, body := adminGet(t, a, "/admin/v1/cluster")
	if code != http.StatusOK {
		t.Fatalf("on = %d %s", code, body)
	}
	for _, secret := range []string{testStatusSecret, testStatusSecretPrevious} {
		for i := 0; i+6 <= len(secret); i++ {
			if strings.Contains(body, secret[i:i+6]) {
				t.Fatalf("the view holds part of a secret, %q: %s", secret[i:i+6], body)
			}
		}
	}
	if strings.Contains(strings.ToLower(body), "secret\":\"") || strings.Contains(body, "*") {
		t.Errorf("a secret is shown as text or a mask: %s", body)
	}
	var v adminCluster
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	keys := make([]string, 0, len(v.Settings))
	for k := range v.Settings {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if want := []string{"secretPreviousSet", "secretSet", "stores", "trustedProxies"}; !slices.Equal(keys, want) {
		t.Errorf("settings %v, want %v", keys, want)
	}
	if string(v.Settings["secretSet"]) != "true" || string(v.Settings["secretPreviousSet"]) != "true" {
		t.Errorf("secrets %s", body)
	}
	if got := string(v.Settings["trustedProxies"]); got != `["127.0.0.1","10.0.0.0/8"]` {
		t.Errorf("trusted proxies %s", got)
	}
	if got := string(v.Settings["stores"]); got != `[{"name":"artifacts","storage":"s3"},{"name":"skills","storage":"s3"},{"name":"pano","storage":"s3"},{"name":"hooks","storage":"s3"}]` {
		t.Errorf("stores %s", got)
	}
	started, err := time.Parse(time.RFC3339Nano, v.Self.StartedAt)
	if err != nil || started.Before(before.Add(-time.Second)) || started.After(time.Now()) {
		t.Errorf("started at %q", v.Self.StartedAt)
	}
	// SQLite: no live list and no lease, only this instance.
	if v.Self.InstanceID != "agentrq-0" || v.Self.UpstreamAddr != "127.0.0.1:8080" || v.Self.Node != nil || len(v.Instances) != 0 || v.Now != "" {
		t.Errorf("self %s", body)
	}
}

// On Postgres the view lists the live instances, this one marked, with
// the database's clock, and this instance's leased node.
func TestAdminClusterListsTheLiveInstances(t *testing.T) {
	dsn := freshPostgres(t)
	a := newTestApp(t, clusterOnPostgres(t, dsn, freeAddr(t)), func(cfg *Config) {
		cfg.Auth.RootAccessToken = testRootToken
		cfg.Idgen.Node = 0
	})
	code, body := adminGet(t, a, "/admin/v1/cluster")
	if code != http.StatusOK {
		t.Fatalf("on = %d %s", code, body)
	}
	var v adminCluster
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatal(err)
	}
	if v.Self.Node == nil || v.Self.Node.Number == 0 || v.Self.Node.Pinned || v.Now == "" || len(v.Instances) != 1 {
		t.Fatalf("view %s", body)
	}
	got := v.Instances[0]
	want := struct {
		ID, UpstreamAddr, LastSeen string
		Draining, Self             bool
	}{ID: "agentrq-0", UpstreamAddr: "127.0.0.1:8080", LastSeen: got.LastSeen, Self: true}
	if !reflect.DeepEqual(got, want) || got.LastSeen == "" {
		t.Errorf("instance %+v", got)
	}
}
