// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: LicenseRef-AgentRQ-Commercial

// The Team Projects UI kit: the inline property pickers and the day button.

import { describe, it, expect, afterEach, vi } from 'vitest';
import { createApp, h, nextTick, reactive } from 'vue';
import { createPinia } from 'pinia';
import PropertyMenu from '../components/projects/PropertyMenu.vue';
import DayButton from '../components/projects/DayButton.vue';
import StatusIcon from '../components/projects/StatusIcon.vue';
import { ISSUE_STATUSES, PRIORITIES, today } from '../utils/projects';
import { useTooltipStore } from '../../stores/tooltipStore';

const mounted = [];
let pinia;

function mount(Component, props = {}, slots = {}) {
  const state = reactive({ ...props });
  const el = document.createElement('div');
  document.body.appendChild(el);
  pinia = createPinia();
  const app = createApp({
    render: () => h(Component, { ...state, 'onUpdate:modelValue': (v) => { state.modelValue = v; state.changes = [...(state.changes || []), v]; } }, slots),
  });
  app.use(pinia);
  app.mount(el);
  mounted.push(app);
  const $ = (s) => el.querySelector(s);
  const $$ = (s) => [...el.querySelectorAll(s)];
  return { el, state, $, $$ };
}

afterEach(() => {
  while (mounted.length) mounted.pop().unmount();
  document.body.innerHTML = '';
});

const key = (el, k, init = {}) => {
  const e = new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true, ...init });
  el.dispatchEvent(e);
  return e;
};

describe('PropertyMenu', () => {
  const statusMenu = (props = {}) => mount(PropertyMenu, { modelValue: 'ongoing', options: ISSUE_STATUSES, ariaLabel: 'Status', ...props }, {
    icon: ({ option }) => (option ? h(StatusIcon, { status: option.value }) : null),
  });
  const trigger = (r) => r.$('[data-test=property-menu]');
  const options = (r) => r.$$('[data-test=property-option]');
  const activeLabel = (r) => r.el.querySelector(`#${CSS.escape(trigger(r).getAttribute('aria-activedescendant'))} > span:not([aria-hidden])`).textContent.trim();

  it('shows the value with its icon, quiet until opened', () => {
    const r = statusMenu();
    const b = trigger(r);
    expect(b.getAttribute('aria-label')).toBe('Status');
    expect(b.getAttribute('aria-haspopup')).toBe('listbox');
    expect(b.getAttribute('role')).toBe('combobox');
    expect(b.getAttribute('aria-expanded')).toBe('false');
    expect(b.getAttribute('aria-disabled')).toBeNull();
    expect(b.className).toContain('h-7');
    expect(b.className).toContain('dark:hover:bg-zinc-800');
    expect(r.$('[data-test=property-value]').textContent).toBe('Ongoing');
    expect(b.querySelector('[data-test=status-icon]').getAttribute('aria-label')).toBe('Ongoing');
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(r.$('[data-test=property-lock]')).toBeNull();
  });

  it('puts each choice\'s icon in a fixed slot, out of its name', async () => {
    const r = statusMenu();
    trigger(r).click();
    await nextTick();
    const slots = r.$$('[data-test=property-option-icon]');
    expect(slots.length).toBe(ISSUE_STATUSES.length);
    expect(slots.every((s) => s.getAttribute('aria-hidden') === 'true' && s.className.includes('w-4'))).toBe(true);
    expect(slots[0].querySelector('[data-test=status-icon]')).not.toBeNull();
  });

  it('keeps the slot for a choice with no icon, and draws none without the icon slot', async () => {
    const milestones = [{ value: '', label: 'No milestone' }, { value: 'm1', label: 'Pages' }];
    const r = mount(PropertyMenu, { modelValue: '', options: milestones, ariaLabel: 'Milestone' }, {
      icon: ({ option }) => (option?.value ? h('i', { 'data-test': 'flag' }) : null),
    });
    trigger(r).click();
    await nextTick();
    const slots = r.$$('[data-test=property-option-icon]');
    expect(slots.length).toBe(2);
    expect(slots[0].querySelector('[data-test=flag]')).toBeNull();
    expect(slots[1].querySelector('[data-test=flag]')).not.toBeNull();

    const bare = mount(PropertyMenu, { modelValue: '', options: milestones, ariaLabel: 'Plain' });
    bare.$$('[data-test=property-menu]').at(-1).click();
    await nextTick();
    expect(bare.$$('[data-test=property-option-icon]').length).toBe(0);
  });

  it('opens on a click at the current value, picks with the mouse, and gives focus back', async () => {
    const r = statusMenu();
    trigger(r).click();
    await nextTick();
    expect(trigger(r).getAttribute('aria-expanded')).toBe('true');
    expect(trigger(r).getAttribute('aria-controls')).toBe(r.$('[role=listbox]').id);
    expect(r.$('[role=listbox]').getAttribute('aria-label')).toBe('Status');
    expect(options(r)).toHaveLength(6);
    expect(activeLabel(r)).toBe('Ongoing');
    expect(options(r)[2].getAttribute('aria-selected')).toBe('true');
    expect(options(r)[2].querySelector('[data-test=property-check]')).not.toBeNull();
    expect(options(r)[2].className).toContain('dark:bg-zinc-800');
    expect(r.$('[data-test=property-options]').className).toContain('dark:bg-zinc-900');
    options(r)[4].dispatchEvent(new MouseEvent('mousemove'));
    await nextTick();
    expect(activeLabel(r)).toBe('Completed');
    options(r)[4].dispatchEvent(new MouseEvent('mousedown', { cancelable: true }));
    await nextTick();
    expect(r.state.modelValue).toBe('completed');
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(document.activeElement).toBe(trigger(r));
    expect(r.$('[data-test=property-value]').textContent).toBe('Completed');
  });

  it('a second click closes it; picking the same value changes nothing', async () => {
    const r = statusMenu();
    trigger(r).click();
    await nextTick();
    trigger(r).click();
    await nextTick();
    expect(r.$('[data-test=property-options]')).toBeNull();
    trigger(r).click();
    await nextTick();
    options(r)[2].dispatchEvent(new MouseEvent('mousedown', { cancelable: true }));
    await nextTick();
    expect(r.state.changes).toBeUndefined();
  });

  it('closes on a press outside without taking focus, and not on one inside', async () => {
    const r = statusMenu();
    trigger(r).click();
    await nextTick();
    r.$('[data-test=property-options]').dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    await nextTick();
    expect(r.$('[data-test=property-options]')).not.toBeNull();
    const outside = document.createElement('button');
    document.body.appendChild(outside);
    outside.focus();
    outside.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
    await nextTick();
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(document.activeElement).toBe(outside);
  });

  it('closes once its trigger is scrolled out of sight, leaving the focus where it is', async () => {
    const r = statusMenu();
    trigger(r).click();
    await nextTick();
    const elsewhere = document.createElement('button');
    document.body.appendChild(elsewhere);
    elsewhere.focus();
    trigger(r).getBoundingClientRect = () => ({ left: 10, right: 110, top: -60, bottom: -32, width: 100, height: 28 });
    document.dispatchEvent(new Event('scroll'));
    await nextTick();
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(document.activeElement).toBe(elsewhere);
  });

  it('works from the keyboard: open, move, wrap, jump, type, pick', async () => {
    const r = statusMenu({ modelValue: 'backlog' });
    const b = trigger(r);
    // Other keys do nothing while it is closed.
    expect(key(b, 'a').defaultPrevented).toBe(false);
    expect(key(b, 'ArrowDown').defaultPrevented).toBe(true);
    await nextTick();
    expect(activeLabel(r)).toBe('Backlog');
    // A second ArrowDown-to-open while open moves instead.
    key(b, 'ArrowDown');
    await nextTick();
    expect(activeLabel(r)).toBe('Not started');
    key(b, 'ArrowUp');
    key(b, 'ArrowUp');
    await nextTick();
    expect(activeLabel(r)).toBe('Rejected');
    key(b, 'Home');
    await nextTick();
    expect(activeLabel(r)).toBe('Backlog');
    key(b, 'End');
    await nextTick();
    expect(activeLabel(r)).toBe('Rejected');
    key(b, 'b');
    await nextTick();
    expect(activeLabel(r)).toBe('Backlog');
    key(b, 'b');
    await nextTick();
    expect(activeLabel(r)).toBe('Blocked');
    // A letter nothing starts with stays put, as does a modified key.
    key(b, 'z');
    key(b, 'c', { ctrlKey: true });
    await nextTick();
    expect(activeLabel(r)).toBe('Blocked');
    expect(key(b, 'Enter').defaultPrevented).toBe(true);
    await nextTick();
    expect(r.state.modelValue).toBe('blocked');
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(document.activeElement).toBe(b);

    key(b, 'ArrowUp');
    await nextTick();
    key(b, 'ArrowDown');
    key(b, ' ');
    await nextTick();
    expect(r.state.modelValue).toBe('completed');
  });

  it('keeps the active option in sight, on opening and as the keys move it, scrolling only the list', async () => {
    // Rows 32px high in a list showing two: the list scrolls, never the page.
    const page = vi.fn();
    const realRect = Element.prototype.getBoundingClientRect;
    Element.prototype.scrollIntoView = page;
    Element.prototype.getBoundingClientRect = function getBoundingClientRect() {
      if (this.getAttribute('role') === 'listbox') return { top: 0, height: 64 };
      if (this.getAttribute('role') !== 'option') return realRect.call(this);
      const i = [...this.parentNode.children].indexOf(this);
      return { top: i * 32 - this.parentNode.scrollTop, height: 32 };
    };
    const clientHeight = Object.getOwnPropertyDescriptor(Element.prototype, 'clientHeight');
    Object.defineProperty(Element.prototype, 'clientHeight', { configurable: true, get() { return 64; } });
    try {
      const r = statusMenu({ modelValue: 'blocked' });
      trigger(r).click();
      await nextTick();
      await nextTick();
      const list = r.$('[role=listbox]');
      const blocked = ISSUE_STATUSES.findIndex((s) => s.value === 'blocked');
      expect(list.scrollTop).toBe((blocked + 1) * 32 - 64);
      key(trigger(r), 'End');
      await nextTick();
      await nextTick();
      expect(list.scrollTop).toBe(ISSUE_STATUSES.length * 32 - 64);
      key(trigger(r), 'Home');
      await nextTick();
      await nextTick();
      expect(list.scrollTop).toBe(0);
      key(trigger(r), 'Escape');
      await nextTick();
      await nextTick();
      expect(page).not.toHaveBeenCalled();
    } finally {
      delete Element.prototype.scrollIntoView;
      Element.prototype.getBoundingClientRect = realRect;
      Object.defineProperty(Element.prototype, 'clientHeight', clientHeight);
    }
    // With nothing to pick, nothing is scrolled to; nor once it closed
    // before the list was drawn.
    const empty = statusMenu({ options: [] });
    trigger(empty).click();
    await nextTick();
    await nextTick();
    const quick = statusMenu();
    trigger(quick).click();
    key(trigger(quick), 'Escape');
    await nextTick();
    await nextTick();
    expect(quick.$('[data-test=property-options]')).toBeNull();
  });

  it('a Space that picked does not click the trigger open again on its keyup', async () => {
    const r = statusMenu();
    const b = trigger(r);
    const up = () => {
      const e = new KeyboardEvent('keyup', { key: ' ', bubbles: true, cancelable: true });
      b.dispatchEvent(e);
      return e;
    };
    // A Space that did not pick is left to the button.
    expect(up().defaultPrevented).toBe(false);
    key(b, 'ArrowDown');
    await nextTick();
    key(b, ' ');
    await nextTick();
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(up().defaultPrevented).toBe(true);
    expect(up().defaultPrevented).toBe(false);
    // Nor does one after an Enter pick.
    key(b, 'ArrowDown');
    await nextTick();
    key(b, 'Enter');
    await nextTick();
    expect(up().defaultPrevented).toBe(false);
    const other = new KeyboardEvent('keyup', { key: 'a', bubbles: true, cancelable: true });
    b.dispatchEvent(other);
    expect(other.defaultPrevented).toBe(false);
  });

  it('closes on Escape without letting a page behind it close too, and on Tab moving on', async () => {
    const r = statusMenu();
    const b = trigger(r);
    const behind = vi.fn();
    document.body.addEventListener('keydown', behind);
    key(b, 'ArrowDown');
    await nextTick();
    const esc = key(b, 'Escape');
    await nextTick();
    expect(esc.defaultPrevented).toBe(true);
    expect(behind).toHaveBeenCalledTimes(1);
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(document.activeElement).toBe(b);
    // Closed, Escape is the page's.
    key(b, 'Escape');
    expect(behind).toHaveBeenCalledTimes(2);

    key(b, 'ArrowDown');
    await nextTick();
    const tab = key(b, 'Tab');
    await nextTick();
    expect(tab.defaultPrevented).toBe(false);
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(r.state.changes).toBeUndefined();
    document.body.removeEventListener('keydown', behind);
  });

  it('with no options, Enter just closes it', async () => {
    const r = mount(PropertyMenu, { modelValue: '', options: [], placeholder: 'No milestone' });
    const b = trigger(r);
    expect(r.$('[data-test=property-value]').textContent).toBe('No milestone');
    expect(r.$('[data-test=property-value]').className).toContain('dark:text-zinc-500');
    expect(b.getAttribute('aria-label')).toBeNull();
    key(b, 'ArrowUp');
    await nextTick();
    expect(b.getAttribute('aria-activedescendant')).toBeNull();
    key(b, 'Enter');
    await nextTick();
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(r.state.changes).toBeUndefined();
  });

  it('disabled: shown, not offered; focusable, it says why under it and in its tooltip', async () => {
    const r = statusMenu({ disabled: true, reason: 'Follows its 2 tasks', lockedTip: 'The status follows the open task. Once it is closed, it is set by hand.' });
    const b = trigger(r);
    expect(b.getAttribute('aria-disabled')).toBe('true');
    expect(b.disabled).toBe(false);
    expect(b.className).toContain('cursor-default');
    expect(r.$('[data-test=property-lock]')).not.toBeNull();
    const reason = r.$('[data-test=property-reason]');
    expect(reason.textContent).toBe('Follows its 2 tasks');
    expect(reason.className).toContain('dark:text-zinc-500');
    expect(b.getAttribute('aria-describedby')).toBe(reason.id);

    b.click();
    key(b, 'ArrowDown');
    await nextTick();
    expect(r.$('[data-test=property-options]')).toBeNull();
    expect(b.getAttribute('aria-expanded')).toBe('false');

    const tip = useTooltipStore(pinia);
    b.dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.visible).toBe(true);
    expect(tip.text).toMatch(/^The status follows the open task/);
    b.dispatchEvent(new MouseEvent('mouseleave'));
    expect(tip.visible).toBe(false);
    b.dispatchEvent(new FocusEvent('focus'));
    expect(tip.visible).toBe(true);
    b.dispatchEvent(new FocusEvent('blur'));
    expect(tip.visible).toBe(false);
  });

  it('an enabled menu with a note shows it, and no tooltip of its own', () => {
    const r = statusMenu({ reason: 'Its tasks are closed; set it by hand.', lockedTip: 'unused' });
    const tip = useTooltipStore(pinia);
    trigger(r).dispatchEvent(new MouseEvent('mouseenter'));
    expect(tip.visible).toBe(false);
    expect(r.$('[data-test=property-reason]').textContent).toBe('Its tasks are closed; set it by hand.');
    expect(r.$('[data-test=property-lock]')).toBeNull();
    // Without a tip, leaving does not hide someone else's.
    const plain = statusMenu({ disabled: true });
    const plainTip = useTooltipStore(pinia);
    plainTip.visible = true;
    trigger(plain).dispatchEvent(new MouseEvent('mouseenter'));
    trigger(plain).dispatchEvent(new MouseEvent('mouseleave'));
    expect(plainTip.visible).toBe(true);
    expect(plain.$('[data-test=property-reason]')).toBeNull();
    expect(trigger(plain).getAttribute('aria-describedby')).toBeNull();
  });

  it('stays within its column, a long value cut short, its whole label in the tooltip only when asked', async () => {
    const long = [{ value: 'i1', label: 'PLT-1 A title long enough to run past the column it sits in' }];
    const r = mount(PropertyMenu, { modelValue: 'i1', options: long, ariaLabel: 'Parent', fullTitle: true });
    const b = trigger(r);
    expect(r.el.firstElementChild.classList.contains('max-w-full')).toBe(true);
    // Its padding hangs past the column as far as its negative margin.
    expect(b.classList.contains('max-w-[calc(100%+0.75rem)]')).toBe(true);
    expect(b.classList.contains('-mx-1.5')).toBe(true);
    expect(r.$('[data-test=property-value]').classList.contains('truncate')).toBe(true);
    expect(r.$('[data-test=property-value]').getAttribute('title')).toBe(long[0].label);

    expect(statusMenu().$('[data-test=property-value]').getAttribute('title')).toBeNull();
    const none = mount(PropertyMenu, { modelValue: '', options: long, placeholder: 'No parent', fullTitle: true });
    expect(none.$('[data-test=property-value]').getAttribute('title')).toBeNull();
  });

  it('as a dialog\'s field: full width, 42px, a chevron, a menu on the right', async () => {
    const r = mount(PropertyMenu, { modelValue: 'none', options: PRIORITIES, field: true, align: 'right', dataTest: 'priority-field' });
    const b = r.$('[data-test=priority-field]');
    expect(b.className).toContain('h-[42px]');
    expect(b.className).toContain('dark:bg-zinc-950');
    expect(r.el.firstElementChild.className).toContain('w-full');
    expect(b.querySelector('svg.ml-auto')).not.toBeNull();
    // Its right edge on the field's: a 208px menu under a 100px field.
    const realRect = Element.prototype.getBoundingClientRect;
    b.getBoundingClientRect = () => ({ left: 700, right: 800, top: 100, bottom: 142, width: 100, height: 42 });
    Element.prototype.getBoundingClientRect = function getBoundingClientRect() {
      const left = parseFloat(this.style.left) || 0;
      return { left, top: parseFloat(this.style.top) || 0, width: 208, height: 120 };
    };
    try {
      b.click();
      await nextTick();
      const menu = r.$('[data-test=property-options]');
      expect(menu.style.position).toBe('fixed');
      expect(menu.style.left).toBe(`${800 - 208}px`);
    } finally {
      Element.prototype.getBoundingClientRect = realRect;
    }
  });

  it('floats inside the window near its right edge, and re-places as a search changes the choices', async () => {
    // The reported bug: an assignee picker by the right edge of a phone ran
    // past the window and gave the page a horizontal scrollbar.
    const realRect = Element.prototype.getBoundingClientRect;
    const [width, height] = [window.innerWidth, window.innerHeight];
    Object.defineProperty(window, 'innerWidth', { configurable: true, value: 390 });
    Object.defineProperty(window, 'innerHeight', { configurable: true, value: 768 });
    Element.prototype.getBoundingClientRect = function getBoundingClientRect() {
      if (this.dataset.test === 'property-menu') return { left: 330, right: 382, top: 700, bottom: 728, width: 52, height: 28 };
      const left = parseFloat(this.style.left) || 0;
      return { left, top: parseFloat(this.style.top) || 0, width: 288, height: 40 + this.querySelectorAll('[role=option]').length * 32 };
    };
    try {
      const r = mount(PropertyMenu, { modelValue: '', options: [], searchable: true, ariaLabel: 'Assignee' });
      trigger(r).click();
      await nextTick();
      const menu = r.$('[data-test=property-options]');
      expect(menu.style.left).toBe(`${390 - 288 - 8}px`);
      // No room under a trigger this low: above it, as tall as the search
      // field; then taller with the answer, its foot still on the trigger.
      expect(menu.style.top).toBe(`${700 - 8 - 40}px`);
      r.state.options = ISSUE_STATUSES;
      await nextTick();
      expect(menu.style.left).toBe(`${390 - 288 - 8}px`);
      expect(menu.style.top).toBe(`${700 - 8 - 40 - ISSUE_STATUSES.length * 32}px`);
      // Closed, a new list places nothing.
      key(trigger(r), 'Escape');
      await nextTick();
      r.state.options = PRIORITIES;
      await nextTick();
      expect(r.$('[data-test=property-options]')).toBeNull();
    } finally {
      Element.prototype.getBoundingClientRect = realRect;
      Object.defineProperty(window, 'innerWidth', { configurable: true, value: width });
      Object.defineProperty(window, 'innerHeight', { configurable: true, value: height });
    }
  });

  it('names a choice or a value cut short on hover', async () => {
    const name = 'Maximiliana Wolkenstein-Abernathy';
    const r = mount(PropertyMenu, { modelValue: 'u1', options: [{ value: 'u1', label: name }], ariaLabel: 'Assignee' });
    const cut = (el, by) => {
      Object.defineProperty(el, 'clientWidth', { configurable: true, value: 100 });
      Object.defineProperty(el, 'scrollWidth', { configurable: true, value: 100 + by });
      el.dispatchEvent(new MouseEvent('mouseenter'));
    };
    const value = r.$('[data-test=property-value]');
    cut(value, 80);
    expect(value.title).toBe(name);
    cut(value, 0);
    expect(value.hasAttribute('title')).toBe(false);
    trigger(r).click();
    await nextTick();
    const label = r.$('[data-test=property-option-label]');
    cut(label, 80);
    expect(label.title).toBe(name);
    // An issue's title is named whole anyway, cut or not.
    const parent = mount(PropertyMenu, { modelValue: 'i1', options: [{ value: 'i1', label: name }], fullTitle: true });
    cut(parent.$('[data-test=property-value]'), 0);
    expect(parent.$('[data-test=property-value]').title).toBe(name);
    // Nothing chosen: the placeholder, if it is cut.
    const none = mount(PropertyMenu, { modelValue: '', options: [], placeholder: 'Unassigned' });
    cut(none.$('[data-test=property-value]'), 10);
    expect(none.$('[data-test=property-value]').title).toBe('Unassigned');
  });

  it('takes number values, and stops listening once gone', async () => {
    const spy = vi.spyOn(document, 'removeEventListener');
    const r = mount(PropertyMenu, { modelValue: 2, options: [{ value: 1, label: 'One' }, { value: 2, label: 'Two' }] });
    expect(r.$('[data-test=property-value]').textContent).toBe('Two');
    trigger(r).click();
    await nextTick();
    mounted.pop().unmount();
    expect(spy).toHaveBeenCalledWith('mousedown', expect.any(Function));
    spy.mockRestore();
  });
});

describe('DayButton', () => {
  const picker = (r) => r.$('[data-test=day-input]');
  const button = (r) => r.$('[data-test=day-button] button');

  it('shows a day as text, spelled out in its label and tooltip', () => {
    const r = mount(DayButton, { modelValue: '2027-01-15', label: 'Target date' });
    expect(r.$('[data-test=day-text]').textContent).toMatch(/^Jan 15/);
    expect(button(r).getAttribute('title')).toBe('Target date: Fri, Jan 15, 2027');
    expect(button(r).getAttribute('aria-label')).toBe('Target date: Fri, Jan 15, 2027');
    expect(button(r).className).toContain('dark:text-zinc-300');
    expect(button(r).className).toContain('dark:hover:bg-zinc-800');
    expect(picker(r).type).toBe('date');
    expect(picker(r).value).toBe('2027-01-15');
    expect(picker(r).getAttribute('tabindex')).toBe('-1');
    expect(picker(r).getAttribute('aria-hidden')).toBe('true');
  });

  it('says today when it is today, on this device\'s calendar', () => {
    const r = mount(DayButton, { modelValue: today(), label: 'Due date' });
    expect(button(r).getAttribute('title')).toMatch(/^Due date: today, /);
  });

  it('shows its placeholder for none, or for anything that is not a day', async () => {
    const r = mount(DayButton, { modelValue: '', placeholder: 'No due date', label: 'Due date' });
    expect(r.$('[data-test=day-text]').textContent).toBe('No due date');
    expect(button(r).getAttribute('aria-label')).toBe('Due date: none');
    expect(button(r).getAttribute('title')).toBe('Due date');
    expect(button(r).className).toContain('dark:text-zinc-500');
    r.state.modelValue = '2027-01-15T10:00';
    await nextTick();
    expect(r.$('[data-test=day-text]').textContent).toBe('No due date');
    expect(mount(DayButton).$('[data-test=day-text]').textContent).toBe('Set date');
  });

  it('opens the browser\'s date picker, within its bounds, and takes the day picked', async () => {
    const r = mount(DayButton, { modelValue: '2027-01-15', min: '2027-01-01', max: '2027-12-31' });
    picker(r).showPicker = vi.fn();
    button(r).click();
    expect(picker(r).showPicker).toHaveBeenCalled();
    expect(picker(r).min).toBe('2027-01-01');
    expect(picker(r).max).toBe('2027-12-31');
    picker(r).value = '2027-02-01';
    picker(r).dispatchEvent(new Event('change'));
    await nextTick();
    expect(r.state.modelValue).toBe('2027-02-01');
    // The same day again is no change.
    picker(r).dispatchEvent(new Event('change'));
    expect(r.state.changes).toEqual(['2027-02-01']);
  });

  it('without showPicker, or refused, focuses the field instead', () => {
    const r = mount(DayButton, { modelValue: '' });
    picker(r).showPicker = () => { throw new Error('NotAllowedError'); };
    button(r).click();
    expect(document.activeElement).toBe(picker(r));
    expect(picker(r).hasAttribute('min')).toBe(false);
  });

  it('clears the day with Delete or Backspace, and leaves other keys alone', async () => {
    const r = mount(DayButton, { modelValue: '2027-01-15' });
    expect(key(button(r), 'Enter').defaultPrevented).toBe(false);
    expect(key(button(r), 'Delete').defaultPrevented).toBe(true);
    await nextTick();
    expect(r.state.modelValue).toBe('');
    // Nothing left to clear.
    expect(key(button(r), 'Backspace').defaultPrevented).toBe(false);
    expect(r.state.changes).toEqual(['']);
    r.state.modelValue = '2027-01-15';
    await nextTick();
    key(button(r), 'Backspace');
    expect(r.state.changes).toEqual(['', '']);
  });

  it('turns a past day red when asked, in both themes', async () => {
    const r = mount(DayButton, { modelValue: '2020-01-01', pastWarning: true });
    expect(button(r).className).toContain('text-red-600');
    expect(button(r).className).toContain('dark:text-red-400');
    r.state.pastWarning = false;
    await nextTick();
    expect(button(r).className).not.toContain('text-red-600');
  });

  it('disabled: no picker, no clearing', () => {
    const r = mount(DayButton, { modelValue: '2027-01-15', disabled: true });
    picker(r).showPicker = vi.fn();
    button(r).click();
    expect(picker(r).showPicker).not.toHaveBeenCalled();
    expect(key(button(r), 'Delete').defaultPrevented).toBe(false);
    expect(r.state.changes).toBeUndefined();
    expect(button(r).getAttribute('aria-disabled')).toBe('true');
    expect(button(r).className).toContain('cursor-default');
    expect(button(r).className).not.toContain('hover:bg-gray-100');
    expect(picker(r).disabled).toBe(true);
  });
});
