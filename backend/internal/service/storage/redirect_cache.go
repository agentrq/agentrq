// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"net/url"
	"strconv"
	"time"

	"github.com/agentrq/agentrq/backend/internal/service/s3"
)

// RedirectCacheFor is how long, at at, a redirect to link, signed by S3,
// may be kept: to the end of the slot it was signed in, as the next one
// signs anew, and never later than a slot before the link expires, so a
// redirect kept is still one to follow. It is 0 for a link it cannot read.
func RedirectCacheFor(link string, at time.Time) time.Duration {
	u, err := url.Parse(link)
	if err != nil {
		return 0
	}
	q := u.Query()
	signed, err := time.Parse("20060102T150405Z", q.Get("X-Amz-Date"))
	if err != nil {
		return 0
	}
	secs, err := strconv.Atoi(q.Get("X-Amz-Expires"))
	if err != nil {
		return 0
	}
	until := signed.Add(s3.SignWindow)
	if last := signed.Add(time.Duration(secs)*time.Second - s3.SignWindow); last.Before(until) {
		until = last
	}
	return max(until.Sub(at), 0)
}
