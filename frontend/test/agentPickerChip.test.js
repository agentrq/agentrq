// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Where the agent picker's popover opens. It keeps inside the edges of the box
 * the chip is typed in: on a phone, before it did, it reached 4px past each
 * side of the reply box it opened from.
 */

import { describe, it, expect, afterEach, vi } from 'vitest';
import { createApp, h } from 'vue';
import { createPinia } from 'pinia';
import AgentPickerChip from '../src/components/AgentPickerChip.vue';
import ComposerBox from '../src/components/ComposerBox.vue';
import { PICKER_AGENTS } from '../src/composables/useAgentPicker';

const rect = ({ left = 0, right = 0, top = 0, bottom = 0 }) =>
  ({ left, right, top, bottom, x: left, y: top, width: right - left, height: bottom - top });

/** Lays the page out as a browser would: the popover 468px wide unless held narrower, 298px tall. */
function layout({ screen, box = null, chip }) {
  vi.stubGlobal('innerWidth', screen.width);
  vi.stubGlobal('innerHeight', screen.height);
  vi.spyOn(Element.prototype, 'getBoundingClientRect').mockImplementation(function () {
    if (box && this.matches('[data-input-box]')) return rect(box);
    if (this.matches('[data-test="agent-picker-chip"]')) return rect(chip);
    if (this.matches('[role="dialog"]')) return rect({ right: Math.min(468, parseFloat(this.style.maxWidth) || 468), bottom: 298 });
    return rect({});
  });
}

const apps = [];
/** The chip in the reply box, as the task page has it, or on its own. */
function mount({ inReplyBox = true } = {}) {
  const host = document.createElement('div');
  document.body.append(host);
  const chip = () => h(AgentPickerChip, { agents: PICKER_AGENTS, selection: { agentId: PICKER_AGENTS[0].id, modelId: '', effort: '' } });
  const app = createApp({ render: () => (inReplyBox ? h(ComposerBox, null, { tools: chip }) : chip()) });
  app.use(createPinia());
  app.mount(host);
  apps.push(app);
  return host;
}

async function open(host) {
  host.querySelector('[data-test="agent-picker-chip"]').click();
  await new Promise((resolve) => setTimeout(resolve, 0));
  const menu = document.body.querySelector('[role="dialog"]');
  return { left: menu.style.left, top: menu.style.top, maxWidth: menu.style.maxWidth };
}

afterEach(() => {
  while (apps.length) apps.pop().unmount();
  document.body.innerHTML = '';
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe('the agent picker popover', () => {
  it('on a phone is as wide as the reply box, and lines up with its edges', async () => {
    layout({ screen: { width: 390, height: 844 }, box: { left: 12, right: 378, top: 728, bottom: 812 }, chip: { left: 134, right: 239, top: 779, bottom: 803 } });
    expect(await open(mount())).toEqual({ left: '12px', top: '473px', maxWidth: '366px' });
  });

  it('on a wide screen opens from the chip, its left edge on the chip’s', async () => {
    layout({ screen: { width: 1400, height: 900 }, box: { left: 481, right: 1351, top: 783, bottom: 867 }, chip: { left: 603, right: 708, top: 834, bottom: 858 } });
    expect(await open(mount())).toEqual({ left: '603px', top: '528px', maxWidth: '870px' });
  });

  it('moves left rather than reach past the box’s right edge', async () => {
    layout({ screen: { width: 1400, height: 900 }, box: { left: 481, right: 1351, top: 783, bottom: 867 }, chip: { left: 1200, right: 1305, top: 834, bottom: 858 } });
    expect((await open(mount())).left).toBe(`${1351 - 468}px`);
  });

  it('with no box around it keeps 8px from the screen’s edges', async () => {
    layout({ screen: { width: 390, height: 844 }, chip: { left: 134, right: 239, top: 779, bottom: 803 } });
    expect(await open(mount({ inReplyBox: false }))).toEqual({ left: '8px', top: '473px', maxWidth: '374px' });
  });
});
