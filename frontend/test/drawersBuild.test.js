// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// @vitest-environment node

import { describe, expect, it } from 'vitest';

import { hashedScriptName } from '../drawers.vite.js';

describe('hashedScriptName', () => {
  // The server keeps a file for a year only when its name matches the
  // backend's drawerScript pattern, so the two must agree.
  it('names a drawer script as the server expects a hashed one', () => {
    expect(hashedScriptName('mermaid', 'code')).toMatch(/^mermaid-[0-9a-f]{8}\.js$/);
  });

  it('changes the name when the content changes, and only then', () => {
    expect(hashedScriptName('math', 'a')).toBe(hashedScriptName('math', 'a'));
    expect(hashedScriptName('math', 'a')).not.toBe(hashedScriptName('math', 'b'));
  });
});
