// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { describe, it, expect } from 'vitest';

import { safeHref } from '../src/utils/safeHref';

describe('safeHref', () => {
  it('keeps an ordinary web link', () => {
    expect(safeHref('https://example.com/x')).toBe('https://example.com/x');
    expect(safeHref(' http://internal/x ')).toBe('http://internal/x');
  });

  it('drops anything that is not plainly the web', () => {
    for (const href of ['file:///etc/passwd', 'javascript:alert(1)', 'data:text/html,x', 'mailto:a@b', '', undefined]) {
      expect(safeHref(href), String(href)).toBe('');
    }
  });
});
