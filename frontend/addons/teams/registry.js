// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * Teams' registry: what other add-ons add to a team, under the `teams` key
 * of their objects (see README.md). Core reads none of it: the bundle and
 * which add-ons are on come from src/addOnRegistry.js, and each part is
 * merged across the add-ons given, so a caller never checks for one.
 */
import { bundledAddOns, whileOn } from '../../src/addOnRegistry';

/**
 * Every bundled add-on's team pages as route records under `/teams/:teamId`,
 * each drawn only while its add-on is on (`isOn(name)`), and named its own
 * in `meta.addOn`.
 */
export function teamPageRoutes(all = bundledAddOns(), isOn) {
  return all.flatMap((a) => (a.teams?.pages ?? []).map((page) => ({
    ...page,
    path: `/teams/:teamId${page.path}`,
    component: whileOn(a.name, page.component, isOn),
    meta: { ...page.meta, addOn: a.name },
  })));
}

/** Their team sections. */
export const teamSections = (addOns) => addOns.flatMap((a) => a.teams?.sections ?? []);

/** Their parts of a team's settings header. */
export const teamSettingsParts = (addOns) => addOns.flatMap((a) => a.teams?.settingsParts ?? []);

// A team's WebMCP part when an add-on gives none.
const NO_WEBMCP = {
  pages: [],
  reads: () => ({}),
  readsText: '',
  readFields: {},
  writes: () => ({}),
  writesText: '',
  writeFields: {},
  tools: () => [],
};

/**
 * What the add-ons given add to Teams' WebMCP tools, each given `kit`: their
 * team pages navigate names, their actions on readTeams and manageTeam with
 * the words and fields that name them, and their tools, joined in order.
 */
export function addOnTeamWebMCP(addOns, kit) {
  const parts = addOns.filter((a) => a.teams?.webmcp).map((a) => ({ ...NO_WEBMCP, ...a.teams.webmcp(kit) }));
  const text = (key) => parts.map((p) => p[key]).join('');
  const fields = (key) => Object.assign({}, ...parts.map((p) => p[key]));
  const calls = (key) => (api) => Object.assign({}, ...parts.map((p) => p[key](api)));
  return {
    pages: parts.flatMap((p) => p.pages),
    reads: calls('reads'),
    readsText: text('readsText'),
    readFields: fields('readFields'),
    writes: calls('writes'),
    writesText: text('writesText'),
    writeFields: fields('writeFields'),
    tools: (api) => parts.flatMap((p) => p.tools(api)),
  };
}
