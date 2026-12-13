// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the edition adds to the app: the only file in core that reaches the
 * commercial code, through `@edition` (edition.vite.js). The commercial
 * build resolves it to src/commercial/index.js; the open-source build to
 * src/openSource.js, which adds nothing, so its bundle holds no commercial
 * module.
 *
 * Core asks here, never the registry: every slot has an empty value, so a
 * caller needs no check for the edition it is in, and an empty slot draws
 * nothing, not a gap.
 */
import registry from '@edition';

/** The registry's slots, each with its empty value where the registry has none. */
export function slotsOf(r) {
  return {
    edition: r.edition,
    // REST calls the edition adds, which its WebMCP tools mirror as the core
    // catalogue mirrors src/api.js.
    api: r.api ?? {},
    // Pages under /teams/<teamId>, as route records without that prefix.
    teamPages: r.teamPages ?? [],
    // A team's sections of those pages: { pattern, landing, editable, nav: { label, to, icon, grid, shown(team) } }.
    teamSections: r.teamSections ?? [],
    // Parts of a team's settings header, each given the team.
    teamSettingsParts: r.teamSettingsParts ?? [],
    // The edition's add-ons, as src/addons.js describes them: a commercial
    // add-on is listed here, never in addons/index.js.
    addOns: r.addOns ?? [],
    // The server config's blocks the admin pages know: their category, sections and help.
    adminConfig: { features: [], sections: {}, help: {}, ...r.adminConfig },
    // Keyboard shortcuts by scope: [{ scope, title, shortcuts }].
    shortcutGroups: r.shortcutGroups ?? [],
    // Where else an event's trigger may create its work: { load, find, Icon, StatusIcon, statusLabel }, or null.
    triggerTargets: r.triggerTargets ?? null,
    // The WebMCP catalogue's additions, given its building blocks.
    webmcp: (kit) => ({ ...NO_WEBMCP, ...r.webmcp?.(kit) }),
  };
}

// The WebMCP catalogue's additions when there are none: nothing to add, and
// the words that end the sentences an edition would go on with.
const NO_WEBMCP = {
  teamPages: [],
  teamReads: () => ({}),
  teamReadsText: '',
  teamReadFields: {},
  teamWrites: () => ({}),
  teamWritesText: '',
  teamWriteFields: {},
  triggerCreateText: '.',
  triggerUpdateText: '',
  triggerTasksText: '',
  triggerFields: {},
  triggerCreateFields: {},
  tools: () => [],
};

const slots = slotsOf(registry);

export const EDITION = slots.edition;
export const editionApi = slots.api;
export const teamPages = slots.teamPages;
export const teamSections = slots.teamSections;
export const teamSettingsParts = slots.teamSettingsParts;
export const editionAddOns = slots.addOns;
export const adminConfig = slots.adminConfig;
export const shortcutGroups = slots.shortcutGroups;
export const triggerTargets = slots.triggerTargets;
export const editionWebMCP = slots.webmcp;

/** The team section a page is in, by its path without the team ('/projects/p1'), or null. */
export function teamSectionAt(path) {
  return teamSections.find((s) => s.pattern.test(path)) ?? null;
}
