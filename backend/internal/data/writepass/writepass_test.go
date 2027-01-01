// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package writepass

import (
	"context"
	"testing"
)

func TestMarks(t *testing.T) {
	ctx := t.Context()
	request, over := WithRequest(ctx)
	for name, c := range map[string]struct {
		ctx                    context.Context
		admin, request, server bool
	}{
		"none":             {ctx: ctx},
		"admin":            {ctx: WithAdmin(ctx), admin: true},
		"server":           {ctx: WithServer(ctx), server: true},
		"request":          {ctx: request, request: true},
		"admin's request":  {ctx: WithAdmin(request), admin: true},
		"copied":           {ctx: Copy(ctx, request), request: true},
		"copied from none": {ctx: Copy(WithAdmin(ctx), ctx), admin: true},
	} {
		if Admin(c.ctx) != c.admin || Request(c.ctx) != c.request || Server(c.ctx) != c.server {
			t.Errorf("%s: admin %v, request %v, server %v", name, Admin(c.ctx), Request(c.ctx), Server(c.ctx))
		}
	}
	copied := Copy(ctx, request)
	over()
	if Request(request) || Request(copied) {
		t.Error("a request's still, though it is over")
	}
}
