// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/agentrq/agentrq/backend/internal/controller/nodelease"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/clusterauth"
	"github.com/agentrq/agentrq/backend/internal/service/config"
)

// ClusterConfig runs this instance as one of several behind the cluster proxy. Off
// by default, and off none of the cluster code runs. Env-only: the instance
// id and address differ per instance, and the stored config is shared.
type ClusterConfig struct {
	Enabled bool `yaml:"enabled"`
	// InstanceID names this instance to the cluster proxy: AGENTRQ_INSTANCE_ID.
	// Unset, it is "node-<node>", the node held in the database, which
	// differs per live instance and stays with a host across restarts.
	InstanceID string `yaml:"instanceId"`
	// InternalAddr is the private host:port /internal/v1/* is served on.
	// Either address may be a port alone: the host is then detected at
	// startup, the source address of the route to Postgres.
	InternalAddr string `yaml:"internalAddr"`
	// UpstreamAddr is the host:port the cluster proxy sends this instance's
	// public traffic to, as the live list of instances names it.
	UpstreamAddr string `yaml:"upstreamAddr"`
	// Secret signs and verifies internal calls; SecretPrevious also
	// verifies, while a secret is rotated.
	Secret         string `yaml:"secret"`
	SecretPrevious string `yaml:"secretPrevious"`
}

// The settings cluster mode refuses to start without, as operators read
// them. Detail, such as the value refused, follows the constant.
const (
	// ErrClusterBlock is a block cluster mode reads that cannot be read;
	// its name and why follow.
	ErrClusterBlock err = "cluster:"
	// ErrClusterStorageNotS3 follows the name of a store not in S3.
	ErrClusterStorageNotS3        err = "must be s3"
	ErrClusterNeedsPostgres       err = "cluster: postgres.enabled (AGENTRQ_POSTGRES_ENABLED) must be true, SQLite cannot run cluster mode: it is one instance's file, and instances send each other events through Postgres"
	ErrClusterNeedsDSN            err = "cluster: postgres.dsn must be set: instances send each other events through Postgres"
	ErrClusterNeedsBucket         err = "cluster: s3.bucket must be set, for avatars and sign-in icons: set it on /admin/config, Storage, S3 (AGENTRQ_S3_BUCKET counts only on a new server's first start)"
	ErrClusterSecretShort         err = "cluster: cluster.secret (AGENTRQ_CLUSTER_SECRET) must be at least"
	ErrClusterSecretPreviousShort err = "cluster: cluster.secretPrevious (AGENTRQ_CLUSTER_SECRET_PREVIOUS) must be at least"
	ErrClusterSSL                 err = "cluster: ssl.enabled must be off, as TLS is terminated in front of the instances, which obtain no certificates: turn it off on /admin/config, Security, SSL (AGENTRQ_SSL_ENABLED counts only on a new server's first start)"
	ErrClusterNeedsTrustedProxies err = "cluster: network.trustedProxies must name the cluster proxy's addresses: set it on /admin/config, Security, Network (AGENTRQ_TRUSTED_PROXIES counts only on a new server's first start)"
	ErrClusterUpstreamAddr        err = "cluster: cluster.upstreamAddr (AGENTRQ_CLUSTER_UPSTREAM_ADDR) must be the host:port the cluster proxy reaches this instance on, or :port to detect the host"
	ErrClusterInternalAddr        err = "cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) must be a host:port, or :port to detect the host"
	ErrClusterInternalOnPublic    err = "cluster: cluster.internalAddr (AGENTRQ_CLUSTER_INTERNAL_ADDR) must not use the public port"
	// ErrClusterInternalNoHost follows an internal address that reached
	// the listener as a port alone.
	ErrClusterInternalNoHost err = "has no host: the internal listener never binds every interface"
	ErrClusterListen         err = "cluster: listen on cluster.internalAddr"
	ErrClusterMembershipPool err = "cluster: the membership pool"
	ErrClusterGuard          err = "cluster: guard the database against a lapsed node lease"
)

// clusterBlobStores are the stores that must all be in S3: another instance
// reads what this one writes.
var clusterBlobStores = []string{"artifacts", "skills", "pano", "hooks"}

// clusterStoreTabs is where each of clusterBlobStores is set on /admin/config.
var clusterStoreTabs = map[string]string{
	"artifacts": "Storage, Artifacts",
	"skills":    "Features, Skills",
	"pano":      "Features, Pano",
	"hooks":     "Features, Hooks",
}

// clusterStores is the storage each of clusterBlobStores is on, which
// checkCluster has read already.
func clusterStores(c config.Service) []entity.ClusterStore {
	out := make([]entity.ClusterStore, 0, len(clusterBlobStores))
	for _, section := range clusterBlobStores {
		var store BlobStorageConfig
		_ = c.Populate(section, &store)
		out = append(out, entity.ClusterStore{Name: section, Storage: strings.ToLower(strings.TrimSpace(store.Storage))})
	}
	return out
}

// checkCluster refuses cluster mode without what several instances need,
// naming the missing setting.
func checkCluster(cfg Config, c config.Service) error {
	cl := cfg.Cluster
	if !cl.Enabled {
		return nil
	}
	pg, err := clusterPostgres(c)
	if err != nil {
		return err
	}
	if !pg.Enabled {
		return ErrClusterNeedsPostgres
	}
	if strings.TrimSpace(pg.DSN) == "" {
		return ErrClusterNeedsDSN
	}
	for _, section := range clusterBlobStores {
		var store BlobStorageConfig
		if err := c.Populate(section, &store); err != nil {
			return fmt.Errorf("%w %s: %w", ErrClusterBlock, section, err)
		}
		if !strings.EqualFold(strings.TrimSpace(store.Storage), blobStorageS3) {
			return fmt.Errorf("cluster: %s.storage %w: set it on /admin/config, %s (AGENTRQ_%s_STORAGE counts only on a new server's first start)",
				section, ErrClusterStorageNotS3, clusterStoreTabs[section], strings.ToUpper(section))
		}
	}
	if _, ok, err := bucketConfig(c); err != nil || !ok {
		return ErrClusterNeedsBucket
	}
	switch {
	case cfg.Idgen.Node > nodelease.MaxNode:
		// Unset, the instance leases one; set, it must fit monoflake's 10 bits.
		return fmt.Errorf("%w: %d", nodelease.ErrConfiguredNode, cfg.Idgen.Node)
	case len(cl.Secret) < clusterauth.MinSecretBytes:
		return fmt.Errorf("%w %d bytes", ErrClusterSecretShort, clusterauth.MinSecretBytes)
	case cl.SecretPrevious != "" && len(cl.SecretPrevious) < clusterauth.MinSecretBytes:
		return fmt.Errorf("%w %d bytes when set", ErrClusterSecretPreviousShort, clusterauth.MinSecretBytes)
	case cfg.SSL.Enabled:
		// Each instance would renew the same certificate on its own, with no
		// shared lock, and overwrite the others' copy in S3.
		return ErrClusterSSL
	case strings.TrimSpace(cfg.Network.TrustedProxies) == "":
		// The owned set believes the proxy's stamp only from a trusted peer.
		return ErrClusterNeedsTrustedProxies
	}
	// A port alone (":8080") is completed at startup with the address
	// detected from the route to Postgres (clusterAddrs).
	if _, port, err := net.SplitHostPort(cl.UpstreamAddr); err != nil || port == "" {
		return fmt.Errorf("%w: %q", ErrClusterUpstreamAddr, cl.UpstreamAddr)
	}
	_, port, err := net.SplitHostPort(cl.InternalAddr)
	if err != nil || port == "" {
		return fmt.Errorf("%w: %q", ErrClusterInternalAddr, cl.InternalAddr)
	}
	// The public server listens on every interface: its port would put
	// /internal/v1/* on the public address.
	if public := strconv.Itoa(cfg.App.Port); port == public {
		return fmt.Errorf("%w (%s): %q", ErrClusterInternalOnPublic, public, cl.InternalAddr)
	}
	return nil
}

// clusterPostgresConfig is what cluster mode reads of the postgres block.
type clusterPostgresConfig struct {
	Enabled bool   `yaml:"enabled"`
	DSN     string `yaml:"dsn"`
}

// clusterPostgres reads the postgres block: the database every instance
// shares, and the notification listener connects to on its own.
func clusterPostgres(c config.Service) (clusterPostgresConfig, error) {
	var pg clusterPostgresConfig
	if err := c.Populate("postgres", &pg); err != nil {
		return pg, fmt.Errorf("%w %s: %w", ErrClusterBlock, "postgres", err)
	}
	return pg, nil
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
