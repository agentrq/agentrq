// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package app

import (
	"fmt"
	"os"
	"strings"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/agentrq/agentrq/backend/internal/service/server"
)

const errNoCertificateBucket err = "ssl.s3.bucket is required when ssl.s3.enabled is true"

// cloudflareTokenEnv set ssl.cloudflareApiToken, which no longer exists:
// certificates are obtained by HTTP-01.
const cloudflareTokenEnv = "AGENTRQ_SSL_CLOUDFLARE_API_TOKEN"

// warnCloudflareToken tells an operator who still sets the token that it can go.
func warnCloudflareToken() {
	if os.Getenv(cloudflareTokenEnv) != "" {
		zlog.Warn().Msg(cloudflareTokenEnv + " is no longer used and can be removed: certificates are obtained by HTTP-01, over port 80")
	}
}

var newCertS3 = s3.NewFromConfig

// newCertStore is the bucket ssl.s3 names, which certificates are shared
// through, or nil when it is not enabled. It is a bucket of its own, apart
// from the s3 section files are stored in.
func newCertStore(cfg s3.Config) (server.CertStore, error) {
	if !cfg.Enabled {
		return nil, nil
	}
	if strings.TrimSpace(cfg.Bucket) == "" {
		return nil, errNoCertificateBucket
	}
	client, err := newCertS3(cfg)
	if err != nil {
		return nil, fmt.Errorf("ssl s3: %w", err)
	}
	return client, nil
}
