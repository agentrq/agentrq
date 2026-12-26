// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * What the WebMCP catalogue is held to, whoever adds to it: this app's own
 * tests check core's tools with these, and an add-on's tests its own.
 */
import { expect } from 'vitest';

/**
 * An input carrying every field any tool asks for, so one object can drive the
 * whole catalogue. Tools destructure what they need and ignore the rest.
 */
export const EVERY_FIELD = {
  workspaceId: 'ws1',
  taskId: 't1',
  destinationWorkspaceId: 'ws2',
  eventId: 'e1',
  triggerId: 'tr1',
  workflowId: 'wf1',
  modelId: 'gemini-2.5-pro',
  effort: 'high',
  stepId: 'st1',
  requestId: 'req1',
  path: '/events',
  name: 'a name',
  content: 'some content',
  title: 'a title',
  body: 'a body',
  text: 'some text',
  description: 'a description',
  status: 'ongoing',
  assignee: 'agent',
  behavior: 'allow',
  action: 'accept',
  content: { answer: 'yes' },
  order: 3,
  allowAllCommands: true,
  cronSchedule: '0 9 * * *',
  channelId: 'C1',
  channelName: 'general',
  payloadGuidelines: 'what to send',
  startEventId: 'e0',
  emitEventId: 'e2',
  includeArchived: true,
  range: '30d',
  token: 'tok',
};

/** An API stand-in that records what the catalogue asked of it. */
export function recordingApi() {
  const calls = [];
  const stub = new Proxy(
    {},
    {
      get: (_target, method) => (...args) => {
        calls.push({ method, args });
        return Promise.resolve(ANSWERS[method] ?? { ok: true });
      },
    }
  );
  return { stub, calls };
}

// What a tool reads before it writes: without it, it stops at the read.
const ANSWERS = { fetchEventTriggers: { eventTriggers: [{ id: EVERY_FIELD.triggerId }] } };

/**
 * The API functions a catalogue's tools call: each tool driven with every
 * field, then with none, and a grouped tool (readGit, manageGitSync) with
 * each action it lists too, since it calls one function per action.
 *
 * Twice over: some tools choose between two API calls depending on what they
 * were given — `listTasks` is per-workspace or global — so a single input
 * would leave one of the two branches unvisited. The empty run is expected to
 * throw for tools with required fields, and those throws are not what is
 * being measured.
 *
 * @param {(api: object) => object[]} build the catalogue on an API
 */
export async function calledBy(build) {
  const { stub, calls } = recordingApi();
  const catalogue = build(stub);
  const drive = (inputs) =>
    Promise.all(catalogue.flatMap((t) => inputs(t).map((input) => Promise.resolve().then(() => t.execute(input, {})).catch(() => {}))));
  await drive(() => [EVERY_FIELD]);
  await drive(() => [{}]);
  await drive((t) => (t.inputSchema.properties.action?.enum || []).flatMap((action) => [{ ...EVERY_FIELD, action }, { action }]));
  return new Set(calls.map((c) => c.method));
}

/** The rules every tool keeps, as [what, check(catalogue)]. */
export const catalogueRules = [
  ['names every tool exactly once', (catalogue) => {
    const names = catalogue.map((t) => t.name);

    expect(new Set(names).size).toBe(names.length);
  }],

  ['describes every tool well enough for an agent to choose it', (catalogue) => {
    for (const t of catalogue) {
      expect(t.name, `${t.name} name`).toMatch(/^[a-zA-Z][a-zA-Z0-9_]*$/);
      expect(t.description.length, `${t.name} description`).toBeGreaterThan(20);
      expect(typeof t.execute, `${t.name} execute`).toBe('function');
    }
  }],

  // The server refuses a site's whole announcement over any of these limits
  // (backend/internal/controller/sitetools/limits.go), so one long description
  // silently unshares the app from every workspace.
  ['stays within the limits the server accepts from a shared site', (catalogue) => {
    expect(catalogue.length).toBeLessThanOrEqual(256);
    for (const t of catalogue) {
      expect(new TextEncoder().encode(t.description).length, `${t.name} description bytes`).toBeLessThanOrEqual(1024);
      expect(JSON.stringify(t.inputSchema).length, `${t.name} schema bytes`).toBeLessThanOrEqual(32 * 1024);
    }
  }],

  // The whole list goes in one socket frame, which the server reads up to a
  // result's 256 KiB plus 64 KiB of envelope (sitetools/socket.go). Over it the
  // browser's connection is dropped, and every site it shares with it.
  ['announces the whole catalogue in one frame the server reads', (catalogue) => {
    const announced = catalogue.map(({ name, description, inputSchema, annotations }) => ({ name, description, inputSchema, annotations }));
    expect(new TextEncoder().encode(JSON.stringify(announced)).length).toBeLessThanOrEqual(256 * 1024);
  }],

  ['gives every tool an object schema listing its required fields', (catalogue) => {
    for (const t of catalogue) {
      expect(t.inputSchema.type, t.name).toBe('object');
      for (const field of t.inputSchema.required) {
        expect(t.inputSchema.properties, `${t.name} requires ${field}`).toHaveProperty(field);
      }
    }
  }],

  ['describes every property, since the description is what the agent reads', (catalogue) => {
    for (const t of catalogue) {
      for (const [field, schema] of Object.entries(t.inputSchema.properties)) {
        expect(schema.description, `${t.name}.${field}`).toBeTruthy();
      }
    }
  }],

  ['never marks a tool both read-only and consequential', (catalogue) => {
    for (const t of catalogue) {
      expect(t.annotations.consequentialHint, t.name).toBe(!t.annotations.readOnlyHint);
    }
  }],

  ['uses camelCase field names, as every other AgentRQ surface does', (catalogue) => {
    for (const t of catalogue) {
      for (const field of Object.keys(t.inputSchema.properties)) {
        expect(field, `${t.name}.${field}`).not.toMatch(/_/);
      }
    }
  }],
];
