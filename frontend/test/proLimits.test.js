// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, expect, it } from 'vitest';
import { TEAM_LIMIT, isTeamLimit, proLimitsMailto } from '../src/utils/proLimits';

describe('the Pro link for a team limit', () => {
  it('tells a team limit from any other refusal', () => {
    expect(isTeamLimit({ status: 403, reason: TEAM_LIMIT })).toBe(true);
    expect(isTeamLimit({ status: 403 })).toBe(false);
    expect(isTeamLimit(null)).toBe(false);
  });

  it('writes a mail with no line of what the server said when it said nothing', () => {
    const url = new URL(proLimitsMailto());
    const body = url.searchParams.get('body');
    expect(url.pathname).toBe('hi@agentrq.com');
    expect(body).not.toContain('What the server said');
    expect(body).not.toMatch(/\n\n\n/);
    expect(body.split('\n')[0]).toBe('Hi AgentRQ team,');
    expect(body.endsWith('Thanks!')).toBe(true);
  });
});
