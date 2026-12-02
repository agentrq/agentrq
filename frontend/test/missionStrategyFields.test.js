// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The mission, with its templates, and the self-learning strategy: one
// component for the General tab of a workspace's and a team workspace's
// settings.

import { describe, it, expect, afterEach } from 'vitest';
import { createApp, h, nextTick, ref } from 'vue';
import MissionStrategyFields from '../src/components/MissionStrategyFields.vue';
import { MISSION_CATEGORIES } from '../src/utils/missionTemplates';

let app;
let el;
afterEach(() => {
  app?.unmount();
  el?.remove();
});

async function mount(props = {}, slots = {}) {
  const mission = ref('Ship.');
  const strategy = ref('Learn.');
  el = document.createElement('div');
  document.body.append(el);
  app = createApp({
    render: () => h(MissionStrategyFields, {
      missionId: 'm', strategyId: 's', ...props,
      mission: mission.value, 'onUpdate:mission': (v) => { mission.value = v; },
      strategy: strategy.value, 'onUpdate:strategy': (v) => { strategy.value = v; },
    }, slots),
  });
  app.mount(el);
  await nextTick();
  return { mission, strategy };
}

const button = (label) => [...el.querySelectorAll('button')].find((b) => b.textContent.trim() === label);

describe('mission and strategy fields', () => {
  it('edits both, and fills the mission from a template', async () => {
    const { mission, strategy } = await mount();
    expect(el.querySelector('label[for=m]').textContent).toBe('Mission Description');
    expect(el.querySelector('#m').value).toBe('Ship.');
    expect(el.querySelector('#s').value).toBe('Learn.');
    expect(el.textContent).toContain('Guidance for the agent to optimize its strategy over time.');

    const note = el.querySelector('#s');
    note.value = 'Learn more.';
    note.dispatchEvent(new Event('input'));
    expect(strategy.value).toBe('Learn more.');

    const coding = MISSION_CATEGORIES.find((c) => c.id === 'coding');
    button('Coding').click();
    await nextTick();
    button('iOS').click();
    await nextTick();
    expect(mission.value).toBe(coding.subcategories.find((t) => t.id === 'ios').mission);
    expect(el.querySelector('#m').value).toBe(mission.value);
  });

  it('locks the strategy when asked, and shows a page\'s own notes under each', async () => {
    await mount({ strategyDisabled: true }, {
      'mission-help': () => h('p', { 'data-test': 'm-note' }, 'Mission note.'),
      'strategy-help': () => h('p', { 'data-test': 's-note' }, 'Strategy note.'),
    });
    expect(el.querySelector('fieldset').disabled).toBe(true);
    expect(el.querySelector('[data-test=m-note]').previousElementSibling.id).toBe('m');
    expect(el.querySelector('[data-test=s-note]').textContent).toBe('Strategy note.');
  });
});
