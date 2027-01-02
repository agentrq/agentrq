<!--
  Copyright 2027 Contextual, Inc. https://agentrq.com
  This notice may not be modified or removed.
  SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
-->

<script setup>
import { ref, shallowRef, computed, watch, nextTick, onMounted } from 'vue';
import { PAUSED_SINCE_LEFT } from '../utils/pausedWork';
import { CANCEL_BUTTON, HELP, LABEL, PRIMARY_BUTTON, SECONDARY_BUTTON, fieldClass } from '../utils/formStyles';
import { useRoute, useRouter } from 'vue-router';
import {
  getWorkflow, updateWorkflow, deleteWorkflow, fetchWorkflowSteps, createWorkflowStep,
  updateWorkflowStep, deleteWorkflowStep, fetchWorkflowTasks, fetchWorkflowText, replaceWorkflowFromText,
  fetchEvents, fetchEventTriggers,
} from '../api';
import { useWorkspaceStore } from '../stores/workspaceStore';
import { useTooltipStore } from '../stores/tooltipStore';
import { useToasts } from '../composables/useToasts';
import { insertAtCursor } from '../utils/insertAtCursor';
import { onWebMCPChange } from '../composables/useWebMCPChanges';
import { eventLabel, nodeTooltip, workspaceLabel } from '../composables/useWorkflowLabels';
import { columnOffsets, enforceEdgeGaps, sharedWidth, stackRows } from '../composables/useWorkflowLayout';
import { agentClientName } from '../composables/useAgentSummary';
import { isFork } from '../composables/useWorkspaceForks';
import AgentLogo from '../components/AgentLogo.vue';
import FormField from '../components/FormField.vue';
import ModalShell from '../components/ModalShell.vue';
import DeleteModal from '../components/DeleteModal.vue';
import DetailActions from '../components/DetailActions.vue';
import WorkflowModal from '../components/WorkflowModal.vue';
import FieldClash from '../components/FieldClash.vue';
import { useChangedElsewhere } from '../composables/useChangedElsewhere';
import { whileSaving } from '../utils/whileSaving';
import LoadingState from '../components/LoadingState.vue';
import { onAddOns, triggerTargets } from '../addons';
import { loadTriggerSources, triggerTarget } from '../utils/triggerTargets';
import SegmentedControl from '../components/SegmentedControl.vue';
import RunRows from '../components/RunRows.vue';
import { TASK_RUN_STATUSES, taskRunRow } from '../utils/runRows';

const route = useRoute();
const router = useRouter();
const workspaceStore = useWorkspaceStore();
const tooltipStore = useTooltipStore();
const { notifyError, notifySuccess, notifyInfo } = useToasts();

const workflowId = route.params.id;

const workflow = ref(null);
const steps = ref([]);
const events = ref([]);
const loading = ref(true);

const mode = ref('graph');

// ── Layout geometry ───────────────────────────────────────────────────────────
// Nodes are auto-placed in alternating columns (event, workspaces, event, …) so
// the graph is readable without anyone arranging it. A node the user has
// dragged gets an entry in `positions` and stops being auto-placed; clearing
// that entry returns it to the automatic spot.

// On a phone none of this applies: the boxes stack, see stackRows.
const ROW_HEIGHT = 88;
// Every box renders at exactly this height (h-[68px]), so an edge anchored at
// half of it meets the box at its middle.
const NODE_HEIGHT = 68;
const CANVAS_PADDING = 32;

const positions = ref({});

function nodeKey(node) {
  if (node.kind === 'event') return `event:${node.eventId}`;
  if (node.kind === 'global') return `global:${node.triggerId}`;
  // Keyed by event alone: the global walk draws one node per event no matter
  // how many subscribers emit it, so a re-join is one node with two incoming
  // edges rather than duplicates that drag independently.
  if (node.kind === 'global-event') return `global-event:${node.eventId}`;
  return `step:${node.stepId}`;
}

// ── Graph model ───────────────────────────────────────────────────────────────
// Derived entirely from steps, so the canvas can never disagree with what will
// actually run.

const eventsById = computed(() => {
  const map = {};
  for (const ev of events.value) map[ev.id] = ev;
  return map;
});

const workspacesById = computed(() => {
  const map = {};
  for (const ws of workspaceStore.workspaces) map[ws.id] = ws;
  return map;
});

// A step's workspace: never a fork, which the server refuses.
const stepWorkspaces = computed(() => workspaceStore.workspaces.filter((ws) => !isFork(ws)));

function eventName(id) {
  return eventLabel(eventsById.value, id);
}

function workspaceName(id) {
  return workspaceLabel(workspacesById.value, id);
}

// The add-ons' kinds of target that are on: a trigger into another kind is
// not listed. Their targets are read only once a global trigger names one: a
// trigger into one creates the add-on's work there and has no workspace.
const targetKinds = onAddOns().then(triggerTargets);
const kinds = ref([]);
const triggerSources = ref([]);
const withoutForeignTargets = (list) => list.filter((t) => !t.targetKind || kinds.value.some((k) => k.kind === t.targetKind));
const kindOf = (trigger) => kinds.value.find((k) => k.kind === trigger.targetKind);

function triggerTargetName(trigger) {
  if (!trigger.targetKind) return workspaceName(trigger.workspaceId);
  return triggerTarget(trigger, triggerSources.value)?.target?.name ?? `(${kindOf(trigger).label} out of reach)`;
}

// stepsByEvent groups the fan-out for each event.
const stepsByEvent = computed(() => {
  const map = {};
  for (const s of steps.value) {
    (map[s.eventId] ||= []).push(s);
  }
  return map;
});

// Global subscribers to the events this workflow passes through, keyed by
// event id. These are `EventTrigger` rows owned by /events, not by this
// workflow — but they DO run when a workflow publishes their event, so hiding
// them would misrepresent what a run actually does. They are drawn locked.
const globalTriggers = ref({});

/** Every event this workflow touches: its start plus everything emitted. */
const graphEventIds = computed(() => {
  const ids = new Set();
  if (workflow.value?.startEventId) ids.add(workflow.value.startEventId);
  for (const s of steps.value) {
    ids.add(s.eventId);
    if (s.emitEventId) ids.add(s.emitEventId);
  }
  return [...ids];
});

// Refetch whenever the set of events changes rather than after each mutation:
// adding a step, clearing an emit, or a text-mode save can all bring a new
// event into the graph, and a watch cannot be forgotten at one of those sites.
watch(graphEventIds, (ids, previous) => {
  if (previous && ids.length === previous.length && ids.every(id => previous.includes(id))) return;
  loadGlobalTriggers();
});

// How far to follow the global chain outward from the workflow. Global
// triggers have no cycle validation of their own (only workflows do), so a
// loop out there is entirely possible and both the fetch and the draw need a
// hard stop rather than relying on the data being acyclic.
const MAX_GLOBAL_CHAIN_DEPTH = 6;

async function loadGlobalTriggers() {
  kinds.value = await targetKinds;
  const seed = graphEventIds.value;
  if (seed.length === 0) {
    globalTriggers.value = {};
    return;
  }

  // Discovery has to iterate, not just map over the workflow's own events: a
  // global subscriber can emit an event that is nowhere in the workflow, and
  // that event has subscribers of its own. Fetching only the seed left every
  // chain looking like it stopped one hop out.
  const byEvent = {};
  let frontier = [...new Set(seed)];
  let depth = 0;

  while (frontier.length > 0 && depth < MAX_GLOBAL_CHAIN_DEPTH) {
    // One request per event, in parallel per level: there is no bulk endpoint,
    // and a graph has a handful of events. A failure degrades that event to
    // "no subscribers" rather than blocking the canvas.
    const results = await Promise.all(frontier.map(async id => {
      try {
        const data = await fetchEventTriggers(id);
        return [id, withoutForeignTargets(data.eventTriggers ?? [])];
      } catch {
        return [id, []];
      }
    }));

    const next = new Set();
    for (const [id, list] of results) {
      byEvent[id] = list;
      for (const trigger of list) {
        // Record every event with no triggers too, so a revisit is not
        // re-fetched and a cycle cannot spin here.
        if (trigger.emitEventId && !(trigger.emitEventId in byEvent)) next.add(trigger.emitEventId);
      }
    }
    frontier = [...next];
    depth += 1;
  }

  // Keep only events that actually have subscribers; the rest were fetched
  // purely to walk the chain.
  globalTriggers.value = Object.fromEntries(
    Object.entries(byEvent).filter(([, list]) => list.length > 0),
  );
  const used = new Set(Object.values(byEvent).flatMap(list => list.map(t => t.targetKind)));
  const named = kinds.value.filter(k => used.has(k.kind));
  if (named.length) triggerSources.value = await loadTriggerSources(named);
}

/**
 * Walks outward from the start event assigning each node a column.
 *
 * An event reachable by several paths is placed once, at its deepest column, so
 * a diamond re-join renders as one node with two incoming edges rather than as
 * duplicates. The visited set also stops the walk on a cyclic graph — cycles
 * are rejected on save, but the canvas must not hang on data that predates that.
 */
const graph = computed(() => {
  const startId = workflow.value?.startEventId;
  if (!startId) return { nodes: [], edges: [], width: 0, height: 0 };

  const eventColumn = {};
  const order = [];

  const queue = [{ eventId: startId, column: 0 }];
  const guard = new Set();
  while (queue.length) {
    const { eventId, column } = queue.shift();
    const seenKey = `${eventId}@${column}`;
    if (guard.has(seenKey)) continue;
    guard.add(seenKey);

    if (eventColumn[eventId] === undefined) order.push(eventId);
    eventColumn[eventId] = Math.max(eventColumn[eventId] ?? 0, column);

    for (const step of stepsByEvent.value[eventId] ?? []) {
      if (step.emitEventId) queue.push({ eventId: step.emitEventId, column: column + 2 });
    }
  }

  const nodes = [];
  const edges = [];
  const eventNodes = {};

  for (const eventId of order) {
    const node = {
      kind: 'event',
      eventId,
      label: eventName(eventId),
      column: eventColumn[eventId],
      height: NODE_HEIGHT,
      isStart: eventId === startId,
    };
    eventNodes[eventId] = node;
    nodes.push(node);
  }

  for (const step of steps.value) {
    const source = eventNodes[step.eventId];
    if (!source) continue; // orphaned step: its source event is unreachable
    const node = {
      kind: 'step',
      stepId: step.id,
      step,
      label: workspaceName(step.workspaceId),
      column: source.column + 1,
      title: step.title,
      height: NODE_HEIGHT,
    };
    nodes.push(node);
    edges.push({ from: source, to: node });
    if (step.emitEventId && eventNodes[step.emitEventId]) {
      edges.push({ from: node, to: eventNodes[step.emitEventId] });
    }
  }

  // Locked nodes for global subscribers, walked breadth-first to the end of the
  // chain. An earlier version drew a single hop on the theory that the onward
  // chain "runs through global triggers, not this workflow" — but that chain is
  // exactly what a run does next, and stopping at one hop made a second-order
  // subscriber look like it did not exist.
  //
  // The event a subscriber publishes still gets its own node rather than an edge
  // into the workflow's node of the same name. That distinction is load-bearing:
  // a global subscriber's task does not carry the workflow, so when it
  // publishes, only that event's *global* subscribers run — the workflow's own
  // steps for it do not. Drawing into the workflow node would claim the run
  // continues here when it has actually left.
  const globalTriggerNodes = {};
  const globalEventNodes = {};
  const globalQueue = order
    .map(eventId => ({ source: eventNodes[eventId], eventId, depth: 0 }))
    .filter(item => item.source);

  while (globalQueue.length > 0) {
    const { source, eventId, depth } = globalQueue.shift();
    if (depth >= MAX_GLOBAL_CHAIN_DEPTH) continue;

    for (const trigger of globalTriggers.value[eventId] ?? []) {
      let node = globalTriggerNodes[trigger.id];
      if (!node) {
        node = {
          kind: 'global',
          triggerId: trigger.id,
          trigger,
          eventId,
          label: triggerTargetName(trigger),
          title: trigger.title,
          column: source.column + 1,
          height: NODE_HEIGHT,
        };
        globalTriggerNodes[trigger.id] = node;
        nodes.push(node);
      }
      edges.push({ from: source, to: node, global: true });

      if (!trigger.emitEventId) continue;

      let emitted = globalEventNodes[trigger.emitEventId];
      if (!emitted) {
        emitted = {
          kind: 'global-event',
          eventId: trigger.emitEventId,
          label: eventName(trigger.emitEventId),
          column: node.column + 1,
          height: NODE_HEIGHT,
        };
        globalEventNodes[trigger.emitEventId] = emitted;
        nodes.push(emitted);
        // Queued only on first sight. Global triggers get no cycle check on
        // save, so a loop out here is real data, not a corrupt edge case —
        // expanding each event once is what makes the walk terminate.
        globalQueue.push({ source: emitted, eventId: trigger.emitEventId, depth: depth + 1 });
      }
      edges.push({ from: node, to: emitted, global: true });
    }
  }

  // A node reached again by a longer path keeps the shorter path's column,
  // which would point an edge backwards. Relax columns rightward until every
  // edge runs left-to-right; the chain is depth-capped, so this converges.
  for (let pass = 0; pass < MAX_GLOBAL_CHAIN_DEPTH * 2; pass++) {
    let moved = false;
    for (const edge of edges) {
      if (edge.to.column <= edge.from.column) {
        edge.to.column = edge.from.column + 1;
        moved = true;
      }
    }
    if (!moved) break;
  }

  // Rows are assigned as a tidy tree over the finished graph rather than by a
  // per-column counter: each leaf takes the next free row and every parent
  // centers on its own children. A flat counter packed each column
  // independently, which kept nodes from colliding but scattered a fan-out's
  // branches across unrelated rows and crossed the edges between them.
  const childrenOf = new Map();
  const hasParent = new Set();
  for (const edge of edges) {
    if (!childrenOf.has(edge.from)) childrenOf.set(edge.from, []);
    childrenOf.get(edge.from).push(edge.to);
    hasParent.add(edge.to);
  }

  const rowOf = new Map();
  const visiting = new Set();
  let nextRow = 0;

  function assignRow(node) {
    if (rowOf.has(node)) return rowOf.get(node);
    // Defensive: workflow cycles are refused on save and the global walk
    // expands each event once, but the canvas must not recurse forever on data
    // that reached storage another way.
    if (visiting.has(node)) return nextRow;
    visiting.add(node);

    const rows = [];
    for (const child of childrenOf.get(node) ?? []) {
      if (visiting.has(child)) continue;
      rows.push(assignRow(child));
    }
    // A parent with exactly one child ends up sharing its row, which is what
    // makes each linear branch — event → step → emitted event → subscriber —
    // read as one straight line.
    const row = rows.length > 0 ? rows.reduce((sum, r) => sum + r, 0) / rows.length : nextRow++;

    rowOf.set(node, row);
    visiting.delete(node);
    return row;
  }

  // Start event first so its branch stays at the top, then any other root, then
  // anything only reachable through a cycle.
  if (eventNodes[startId]) assignRow(eventNodes[startId]);
  for (const node of nodes) if (!hasParent.has(node)) assignRow(node);
  for (const node of nodes) assignRow(node);

  const boxWidth = sharedWidth(nodes);
  for (const node of nodes) {
    node.row = rowOf.get(node) ?? 0;
    node.width = boxWidth;
  }

  const columnX = columnOffsets(nodes, CANVAS_PADDING);
  for (const node of nodes) {
    const override = positions.value[nodeKey(node)];
    node.x = override?.x ?? columnX[node.column];
    node.y = override?.y ?? CANVAS_PADDING + node.row * ROW_HEIGHT;
  }
  enforceEdgeGaps(edges);

  const width = Math.max(...nodes.map(n => n.x + n.width), 0) + CANVAS_PADDING;
  const height = Math.max(...nodes.map(n => n.y + n.height), 0) + CANVAS_PADDING;

  return { nodes, edges, width, height };
});

const stack = computed(() => stackRows(graph.value.nodes, graph.value.edges));

/** A curve from the right edge of one node to the left edge of the next. */
function edgePath(edge) {
  const x1 = edge.from.x + edge.from.width;
  const y1 = edge.from.y + edge.from.height / 2;
  const x2 = edge.to.x;
  const y2 = edge.to.y + edge.to.height / 2;
  const bend = Math.max(30, (x2 - x1) / 2);
  return `M ${x1} ${y1} C ${x1 + bend} ${y1}, ${x2 - bend} ${y2}, ${x2} ${y2}`;
}

// Orphans are steps whose source event no longer sits on any path from the
// start event — usually because the start event changed. They would silently
// never fire, so they get called out rather than hidden.
const orphanSteps = computed(() => {
  const drawn = new Set(graph.value.nodes.filter(n => n.kind === 'step').map(n => n.stepId));
  return steps.value.filter(s => !drawn.has(s.id));
});

// Dead ends: an event that nothing consumes. Legal, but usually a mistake, so
// it is surfaced as a warning rather than an error.
const deadEndEvents = computed(() => {
  const consumed = new Set(steps.value.map(s => s.eventId));
  const emitted = steps.value.filter(s => s.emitEventId).map(s => s.emitEventId);
  return [...new Set(emitted.filter(id => !consumed.has(id)))];
});

// ── Cycle prevention ──────────────────────────────────────────────────────────

/** Whether `fromEventId -> emitEventId` would close a loop in the current graph. */
function wouldCreateCycle(fromEventId, emitEventId) {
  if (!emitEventId) return false;
  if (emitEventId === fromEventId) return true;
  const adjacency = {};
  for (const s of steps.value) {
    if (s.emitEventId) (adjacency[s.eventId] ||= []).push(s.emitEventId);
  }
  const seen = new Set();
  const stack = [emitEventId];
  while (stack.length) {
    const current = stack.pop();
    if (current === fromEventId) return true;
    if (seen.has(current)) continue;
    seen.add(current);
    stack.push(...(adjacency[current] ?? []));
  }
  return false;
}

/** Events the open step may emit: everything that would not close a loop. */
const legalEmitEvents = computed(() => events.value.filter(ev => !wouldCreateCycle(stepForm.value.eventId, ev.id)));

// ── Node repositioning ────────────────────────────────────────────────────────

let draggingNode = null;
// A press that moved is a drag, and must not also open the step it ends on.
let dragged = false;
const DRAG_THRESHOLD = 4;

function startNodeDrag(node, e) {
  if (e.button !== 0) return;
  dragged = false;
  // Stacked on a phone, a box has no position to change.
  if (getComputedStyle(e.currentTarget).position !== 'absolute') return;
  draggingNode = { key: nodeKey(node), x: node.x, y: node.y, startX: e.clientX, startY: e.clientY };
  window.addEventListener('pointermove', onNodeDragMove);
  window.addEventListener('pointerup', endNodeDrag, { once: true });
}

function onNodeDragMove(e) {
  const { key, x, y, startX, startY } = draggingNode;
  const dx = e.clientX - startX;
  const dy = e.clientY - startY;
  if (!dragged && Math.hypot(dx, dy) < DRAG_THRESHOLD) return;
  dragged = true;
  positions.value = {
    ...positions.value,
    [key]: { x: Math.max(0, Math.round(x + dx)), y: Math.max(0, Math.round(y + dy)) },
  };
}

async function endNodeDrag() {
  window.removeEventListener('pointermove', onNodeDragMove);
  draggingNode = null;
  if (dragged) await persistLayout();
}

const hasManualLayout = computed(() => Object.keys(positions.value).length > 0);

async function persistLayout() {
  try {
    await updateWorkflow(workflowId, { layout: JSON.stringify(positions.value) });
  } catch {
    // Layout is presentational: a failed save costs the arrangement, not the
    // graph, so it is not worth interrupting the user with a toast.
  }
}

async function resetLayout() {
  positions.value = {};
  await persistLayout();
  notifySuccess('Layout reset');
}

// ── Mutations ─────────────────────────────────────────────────────────────────

// ── Step editor ───────────────────────────────────────────────────────────────
// A step is a task template, so its title and instructions are the substance of
// what the agent will actually be asked to do. Generating them silently made
// every step say the same uninformative thing, so adding one opens this form
// instead of writing a placeholder.

// Template tokens the consumer substitutes at fire time. Declared here rather
// than inline: a literal {{ in a template is parsed as interpolation, even
// quoted inside an attribute.
const TOKEN_PAYLOAD = '{' + '{EVENT_PAYLOAD}' + '}';
const TOKEN_FAQ = '{' + '{EVENT_FAQ}' + '}';
// The only token a title takes: the event's one-line subject, which a hook sets.
const TOKEN_SUBJECT = '{' + '{EVENT_SUBJECT}' + '}';

const stepForm = ref(null);
const savingStep = ref(false);
const bodyInputRef = ref(null);
const titleInputRef = ref(null);

/** Open the editor for a step that runs when an event fires. */
function openStepFormForNew(eventId) {
  stepForm.value = {
    mode: 'create',
    eventId,
    workspaceId: '',
    title: '',
    body: TOKEN_PAYLOAD,
    assignee: 'agent',
    allowAllCommands: false,
    emitEventId: '',
    stepId: null,
  };
  stepElsewhere.value = null;
}

/** A press anywhere on a step's card edits it, unless it was a drag. */
function pressCard(node) {
  const wasDrag = dragged;
  dragged = false;
  if (node.kind === 'step' && !wasDrag) openStepFormForEdit(node.step);
}

const stepFields = (step) => ({
  workspaceId: step.workspaceId,
  title: step.title,
  body: step.body ?? '',
  assignee: step.assignee || 'agent',
  allowAllCommands: !!step.allowAllCommands,
  emitEventId: step.emitEventId || '',
});

// The step being edited: what of it changed elsewhere too.
const stepElsewhere = shallowRef(null);

/** Open the editor for an existing step, so instructions stay changeable. */
function openStepFormForEdit(step) {
  stepForm.value = { mode: 'edit', eventId: step.eventId, stepId: step.id, ...stepFields(step) };
  stepElsewhere.value = useChangedElsewhere(stepForm.value);
}

function closeStepForm() {
  stepForm.value = null;
}

/** Insert a template token at the caret rather than always appending. */
function insertToken(token) {
  const form = stepForm.value;
  if (!form) return;
  const el = bodyInputRef.value;
  if (!el || typeof el.selectionStart !== 'number') {
    form.body = `${form.body}${form.body && !form.body.endsWith('\n') ? '\n' : ''}${token}`;
    return;
  }
  const start = el.selectionStart;
  const end = el.selectionEnd;
  form.body = form.body.slice(0, start) + token + form.body.slice(end);
  nextTick(() => {
    el.focus();
    el.setSelectionRange(start + token.length, start + token.length);
  });
}

/** Insert the subject token into the title at the caret, as the trigger form does. */
async function insertSubject() {
  const el = titleInputRef.value;
  const { value, caret } = insertAtCursor(stepForm.value.title, TOKEN_SUBJECT, el);
  stepForm.value.title = value;
  await nextTick();
  el.focus();
  el.setSelectionRange(caret, caret);
}

async function saveStepForm() {
  const form = stepForm.value;
  if (!form) return;
  if (!form.workspaceId) {
    notifyError('Choose a workspace');
    return;
  }
  if (!form.title.trim()) {
    notifyError('Title is required');
    return;
  }
  savingStep.value = true;
  try {
    if (form.mode === 'edit') {
      await whileSaving(saveStepChanges(form));
    } else {
      const data = await whileSaving(createWorkflowStep(workflowId, stepPayload(form)));
      steps.value = [...steps.value, data.workflowStep];
      closeStepForm();
    }
  } catch (e) {
    notifyError(e.message);
    if (form.mode === 'edit') await loadSteps(); // the delete may have landed
  } finally {
    savingStep.value = false;
  }
}

const stepPayload = (form) => ({
  eventId: form.eventId,
  workspaceId: form.workspaceId,
  emitEventId: form.emitEventId,
  title: form.title.trim(),
  body: form.body,
  assignee: form.assignee,
  allowAllCommands: form.assignee === 'agent' && form.allowAllCommands,
});

const STEP_GONE = 'This step was deleted somewhere else';

// A step left open may have changed since: it is read again, and only what was
// changed here is written.
async function saveStepChanges(form) {
  const { workflowSteps = [], updatesKeepOmitted } = await fetchWorkflowSteps(workflowId);
  // Cancelled meanwhile: what is open now is another dialog's.
  if (stepForm.value !== form) return;
  const saved = workflowSteps.find(s => s.id === form.stepId);
  if (!saved) {
    steps.value = workflowSteps;
    closeStepForm();
    notifyError(STEP_GONE);
    return;
  }
  // Allow-all is asked about together with where it applies and who works there.
  const { opened } = stepElsewhere.value;
  const held = [];
  if (form.allowAllCommands && !opened.allowAllCommands) held.push('workspaceId', 'assignee');
  if (form.workspaceId !== opened.workspaceId || form.assignee !== opened.assignee) held.push('allowAllCommands');
  const changed = stepElsewhere.value.changes(stepFields(saved), held);
  if (!changed) {
    await nextTick();
    document.querySelector('[data-test="step-form"] [role="status"][tabindex="-1"]').focus();
    return;
  }
  steps.value = workflowSteps;
  if (!changed.length) notifyInfo('No changes to save');
  else if (updatesKeepOmitted) await patchStep(saved.id, stepPart(form, changed));
  else await replaceStep(saved.id, stepPayload(form));
  closeStepForm();
}

// Only the fields changed here. How it runs goes with a move.
function stepPart(form, changed) {
  const keys = new Set(changed);
  if (keys.has('workspaceId')) keys.add('assignee');
  if (keys.has('assignee')) keys.add('allowAllCommands');
  const all = stepPayload(form);
  // Turned on, it is for the workspace shown here.
  if (keys.has('allowAllCommands') && all.allowAllCommands) keys.add('workspaceId');
  return Object.fromEntries([...keys].map(key => [key, all[key]]));
}

async function patchStep(stepId, changes) {
  const { workflowStep } = await updateWorkflowStep(workflowId, stepId, changes);
  steps.value = steps.value.map(s => (s.id === stepId ? workflowStep : s));
}

// A server with no update for a step: delete, then create. Delete first:
// creating first would briefly double the fan-out for its event.
async function replaceStep(stepId, payload) {
  await deleteWorkflowStep(workflowId, stepId);
  const { workflowStep } = await createWorkflowStep(workflowId, payload);
  // Carry the manual position across, or the node would jump back to its
  // automatic slot purely because its id changed.
  const { [`step:${stepId}`]: previous, ...rest } = positions.value;
  if (previous) {
    positions.value = { ...rest, [`step:${workflowStep.id}`]: previous };
    persistLayout();
  }
  steps.value = [...steps.value.filter(s => s.id !== stepId), workflowStep];
}

async function stopEmit(stepId) {
  const { workflowSteps = [], updatesKeepOmitted } = await fetchWorkflowSteps(workflowId);
  steps.value = workflowSteps;
  const saved = workflowSteps.find(s => s.id === stepId);
  if (!saved) notifyError(STEP_GONE);
  else if (updatesKeepOmitted) await patchStep(stepId, { emitEventId: '' });
  else await replaceStep(stepId, { eventId: saved.eventId, ...stepFields(saved), emitEventId: '' });
}

/** Stop a step firing its event, which ends the chain there. */
async function clearStepEmit(step) {
  try {
    await whileSaving(stopEmit(step.id));
  } catch (e) {
    notifyError(e.message);
    await loadSteps(); // the delete may have landed
  }
}

async function removeStep(step) {
  try {
    await deleteWorkflowStep(workflowId, step.id);
    steps.value = steps.value.filter(s => s.id !== step.id);
  } catch (e) {
    notifyError(e.message);
  }
}

// The header's Edit: name, description and start event, in a dialog. A new
// start event changes which triggers hang off the graph.
const editingWorkflow = ref(false);

async function onWorkflowSaved(saved) {
  editingWorkflow.value = false;
  workflow.value = saved;
  notifySuccess('Workflow saved');
  await Promise.all([
    loadGlobalTriggers(),
    mode.value === 'text' && !textDirty.value ? loadText() : null,
  ]);
}

const showDeleteWorkflowModal = ref(false);

async function handleDeleteWorkflow() {
  try {
    await deleteWorkflow(workflowId);
    notifySuccess('Workflow deleted');
    router.push('/workflows');
  } catch (e) {
    notifyError(e.message);
  } finally {
    showDeleteWorkflowModal.value = false;
  }
}

async function setStartEvent(eventId) {
  try {
    const data = await updateWorkflow(workflowId, { startEventId: eventId });
    workflow.value = data.workflow;
  } catch (e) {
    notifyError(e.message);
  }
}

// ── Text mode ─────────────────────────────────────────────────────────────────

const text = ref('');
const textDirty = ref(false);
const textError = ref(null);
const savingText = ref(false);
// What the editor was opened from, and the saved workflow when it changed
// under an edit.
let openedText = '';
let openedVersion = '';
const textClash = ref(null);

// `written` is the text just saved: what was typed since stays in the editor.
async function loadText(written) {
  try {
    const data = await fetchWorkflowText(workflowId);
    openedText = data.text ?? '';
    openedVersion = data.version;
    textClash.value = null;
    textError.value = null;
    if (written !== undefined && text.value !== written) return;
    text.value = openedText;
    textDirty.value = false;
  } catch (e) {
    notifyError(e.message);
  }
}

async function switchMode(next) {
  if (next === mode.value) return;
  // Unsaved text survives a look at the runs, so only a clean editor re-reads.
  if (next === 'text' && !textDirty.value) await loadText();
  if (next === 'graph' && textDirty.value) {
    notifyError('Save or discard your text changes first');
    return;
  }
  mode.value = next;
}

// The text can read the same while a step's instructions changed under it.
function showTextClash({ text: saved, version }) {
  textClash.value = { text: saved, version, same: saved === openedText };
}

// A text cannot be saved in parts, so a workflow changed since the editor was
// opened is not written over: both are shown.
async function sendText() {
  if (!textDirty.value || text.value === openedText) {
    await loadText();
    notifyInfo('No changes to save');
    return;
  }
  // An older server checks nothing, so the page does.
  if (!openedVersion) {
    const now = await fetchWorkflowText(workflowId);
    if ((now.text ?? '') !== openedText) {
      showTextClash({ text: now.text ?? '', version: now.version });
      return;
    }
  }
  const written = text.value;
  try {
    await replaceWorkflowFromText(workflowId, written, openedVersion);
  } catch (e) {
    if (!e.current) throw e;
    showTextClash(e.current);
    return;
  }
  notifySuccess('Workflow saved');
  await Promise.all([loadText(written), loadWorkflow(), loadSteps()]);
}

async function saveText() {
  savingText.value = true;
  textError.value = null;
  try {
    await whileSaving(sendText());
  } catch (e) {
    textError.value = { message: e.message, line: e.line ?? null };
  } finally {
    savingText.value = false;
  }
}

function keepMyText() {
  openedText = textClash.value.text;
  openedVersion = textClash.value.version;
  textClash.value = null;
}

function useSavedText() {
  text.value = textClash.value.text;
  textDirty.value = false;
  keepMyText();
}

async function discardText() {
  await loadText();
}

const MODES = [
  { value: 'graph', label: 'Graph', test: 'workflow-mode-graph' },
  { value: 'text', label: 'Text', test: 'workflow-mode-text' },
  { value: 'runs', label: 'Runs', test: 'workflow-mode-runs' },
];
// Dashed: it runs, but this workflow does not own it, so it is not edited here.
const NODE_LOOK = {
  event: 'bg-violet-50 dark:bg-violet-900/20 border-violet-200 dark:border-violet-900/60',
  'global-event': 'bg-violet-50/40 dark:bg-violet-900/10 border-dashed border-violet-200 dark:border-violet-900/50',
  step: 'bg-white dark:bg-zinc-900 border-gray-200 dark:border-zinc-800 hover:border-gray-300 dark:hover:border-zinc-600',
  global: 'bg-gray-50/60 dark:bg-zinc-900/40 border-dashed border-gray-300 dark:border-zinc-700',
};
// On a phone a branch hangs on the line a workspace's forks do: the line this
// far into the card above, and the card this much further in.
const RAIL = 10;
const INDENT = 24;
const railLeft = (level, depth) => `${(level - depth) * INDENT + RAIL - 1}px`;
const RAIL_LINE = 'lg:hidden absolute -top-[17px] border-l-2 border-gray-300 dark:border-zinc-700';

const CARD_BUTTON = 'size-6 pointer-coarse:w-10 pointer-coarse:h-11 shrink-0 inline-flex items-center justify-center rounded-lg cursor-pointer transition-colors outline-none focus-visible:ring-2 focus-visible:ring-gray-900/20 dark:focus-visible:ring-white/25';
const STEP_BUTTON = `${CARD_BUTTON} text-gray-400 dark:text-zinc-500 hover:text-gray-800 dark:hover:text-zinc-100`;

const TOKEN_CHIP = 'text-[10px] font-mono text-violet-600 dark:text-violet-400 bg-violet-50 dark:bg-violet-900/20 hover:bg-violet-100 dark:hover:bg-violet-900/40 px-1.5 py-0.5 rounded transition-colors';

const isEvent = (node) => node.kind === 'event' || node.kind === 'global-event';

/** The agent attached to a box's workspace, for its icon. */
const agentOf = (node) => agentClientName(workspacesById.value[(node.step ?? node.trigger).workspaceId]);

const ASSIGNEES = [
  { value: 'agent', label: 'Agent', test: 'step-assignee-agent' },
  { value: 'human', label: 'Human', test: 'step-assignee-human' },
];
const assigneeName = (value) => ASSIGNEES.find(a => a.value === value).label;
const YOLO = [
  { value: true, label: 'On', test: 'step-yolo-on' },
  { value: false, label: 'Off', test: 'step-yolo-off' },
];

// ── Tasks ─────────────────────────────────────────────────────────────────────

const tasks = ref([]);
const loadingTasks = ref(false);
const tasksFailed = ref('');

async function loadTasks({ quiet = false } = {}) {
  if (!quiet) loadingTasks.value = true;
  try {
    const data = await fetchWorkflowTasks(workflowId);
    tasks.value = data.tasks ?? [];
    tasksFailed.value = '';
  } catch (e) {
    // A list on screen stays; a first read that failed says so, with Try again.
    if (quiet && !tasksFailed.value) notifyError(e.message);
    else tasksFailed.value = e.message;
  } finally {
    loadingTasks.value = false;
  }
}

// The Runs tab's rows: every task a run of this workflow made.
const taskRows = computed(() => tasks.value.map((t) => taskRunRow(t, workspaceName(t.workspaceId))));

// ── Loading ───────────────────────────────────────────────────────────────────

async function loadWorkflow() {
  const data = await getWorkflow(workflowId);
  workflow.value = data.workflow;
  if (data.workflow.layout) {
    // Layout is opaque to the backend, so a malformed blob is possible; an
    // unreadable arrangement should fall back to auto-layout, not break the view.
    try {
      positions.value = typeof data.workflow.layout === 'string'
        ? JSON.parse(data.workflow.layout)
        : data.workflow.layout;
    } catch {
      positions.value = {};
    }
  }
}

async function loadSteps() {
  const data = await fetchWorkflowSteps(workflowId);
  steps.value = data.workflowSteps ?? [];
}

const showDeleteStepModal = ref(false);
const deletingStep = ref(null);

function confirmDeleteStep(step) {
  deletingStep.value = step;
  showDeleteStepModal.value = true;
}

async function handleDeleteStep() {
  if (deletingStep.value) await removeStep(deletingStep.value);
  showDeleteStepModal.value = false;
  deletingStep.value = null;
}

onMounted(async () => {
  loading.value = true;
  try {
    if (!workspaceStore.workspaces.length) await workspaceStore.fetchWorkspaces();
    const [, , eventsRes] = await Promise.all([
      loadWorkflow(),
      loadSteps(),
      fetchEvents().catch(() => ({ events: [] })),
    ]);
    events.value = eventsRes.events ?? [];
    await Promise.all([loadTasks(), loadGlobalTriggers()]);
  } catch (e) {
    notifyError(e.message);
  } finally {
    loading.value = false;
  }
});

// A browser agent's change: re-read everything in place. The text editor is
// left alone while it holds unsaved edits, since reloading would discard them.
onWebMCPChange(async () => {
  const [, , eventsRes] = await Promise.all([loadWorkflow(), loadSteps(), fetchEvents()]);
  events.value = eventsRes.events ?? [];
  await Promise.all([
    loadTasks({ quiet: true }),
    loadGlobalTriggers(),
    mode.value === 'text' && !textDirty.value ? loadText() : null,
  ]);
});
</script>

<template>
  <div class="flex flex-col h-full w-full overflow-y-auto custom-scrollbar">
    <!-- Header: the name, the tabs, then the workflow's own actions, as on
         an event's page. Under 1024px, where they leave the name no room, the
         tabs take a row of their own.
         leading-none: a second font makes the title's box taller than its line. -->
    <div class="w-full px-4 py-2 mb-6 shrink-0 flex flex-wrap items-start gap-x-4 gap-y-3">
      <div class="min-w-0 flex-1 basis-0">
        <h1 class="text-lg md:text-2xl font-black text-gray-800 dark:text-zinc-200 tracking-tight leading-tight truncate">
          <RouterLink to="/workflows" class="opacity-50 hover:opacity-100 transition-opacity">Workflows</RouterLink>
          <span class="mx-1.5 text-gray-300 dark:text-zinc-700 font-medium" aria-hidden="true">/</span>
          <span class="font-mono md:leading-none" data-test="workflow-name">{{ workflow?.name }}</span>
        </h1>
        <p v-if="workflow?.description" data-test="workflow-description" class="text-xs text-gray-500 dark:text-zinc-400 mt-0.5">{{ workflow.description }}</p>
      </div>
      <button v-if="mode === 'graph' && hasManualLayout" type="button" data-test="layout-reset" @click="resetLayout" class="hidden lg:inline-flex" :class="CANCEL_BUTTON">Reset Layout</button>
      <!-- 39px tall, so 3.5px higher to be centred beside the title. -->
      <div class="order-last basis-full lg:order-none lg:basis-auto lg:relative lg:-top-[3.5px]">
        <SegmentedControl uppercase :options="MODES" :model-value="mode" @update:model-value="switchMode" aria-label="View" />
      </div>
      <DetailActions v-if="workflow" edit-label="Edit workflow" edit-test="workflow-edit" delete-label="Delete workflow" delete-test="workflow-delete"
        @edit="editingWorkflow = true" @delete="showDeleteWorkflowModal = true" />
    </div>

    <LoadingState v-if="loading" label="Loading workflow…" class="py-20" />

    <div v-else class="px-4 space-y-8 pb-10">
      <!-- No start event yet -->
      <div v-if="mode !== 'runs' && !workflow?.startEventId" class="bg-white dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl p-5 space-y-3">
        <div>
          <h2 class="text-sm font-bold text-gray-800 dark:text-zinc-200">Pick a start event</h2>
          <p class="text-[11px] text-gray-400 dark:text-zinc-500 mt-0.5">
            A run begins when this event fires. Everything else hangs off it.
          </p>
        </div>
        <select data-test="workflow-start-pick" aria-label="Start event" :class="[fieldClass(), 'font-mono']"
          @change="setStartEvent($event.target.value)">
          <option value="">Choose an event…</option>
          <option v-for="ev in events" :key="ev.id" :value="ev.id">{{ ev.name }}</option>
        </select>
      </div>

      <!-- ── Graph mode ── -->
      <template v-else-if="mode === 'graph'">
        <!-- Columns joined by arrows on a wide screen. Below lg the same boxes
             stack in reading order, so nothing scrolls sideways. -->
        <div class="lg:overflow-auto custom-scrollbar lg:border lg:border-gray-200 lg:dark:border-zinc-800 lg:rounded-xl lg:bg-gray-50/50 lg:dark:bg-zinc-950/50">
          <div class="relative flex flex-col gap-4 lg:block lg:w-[var(--canvas-w)] lg:h-[var(--canvas-h)]" :style="{ '--canvas-w': graph.width + 'px', '--canvas-h': graph.height + 'px' }">
            <!-- Edges. currentColor + a text class is how the rest of the app
                 gets theme-aware SVG. -->
            <svg class="hidden lg:block absolute inset-0 pointer-events-none text-gray-300 dark:text-zinc-600" :width="graph.width" :height="graph.height">
              <defs>
                <marker id="wf-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                  <path d="M 3 1 L 8 5 L 3 9" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round" />
                </marker>
              </defs>
              <path
                v-for="(edge, i) in graph.edges"
                :key="i"
                :d="edgePath(edge)"
                fill="none"
                stroke="currentColor"
                stroke-width="1.5"
                :stroke-dasharray="edge.global ? '4 3' : undefined"
                :opacity="edge.global ? 0.6 : 1"
                marker-end="url(#wf-arrow)" />
            </svg>

            <div
              v-for="{ node, depth, link, rails } in stack"
              :key="nodeKey(node)"
              data-test="workflow-node"
              class="relative ml-[var(--indent)] lg:ml-0 lg:absolute lg:left-[var(--x)] lg:top-[var(--y)] lg:w-[var(--w)] h-[68px] px-3.5 flex flex-col justify-center gap-1 select-none rounded-xl border transition-colors lg:cursor-grab lg:active:cursor-grabbing"
              :style="{ '--x': node.x + 'px', '--y': node.y + 'px', '--w': node.width + 'px', '--indent': depth * INDENT + 'px' }"
              :class="NODE_LOOK[node.kind]"
              @click="pressCard(node)"
              @pointerdown="startNodeDrag(node, $event)"
              @mouseenter="tooltipStore.show($event, nodeTooltip(node), 'top')"
              @mouseleave="tooltipStore.hide()">
              <span v-for="level in rails" :key="level" data-test="stack-rail" :class="RAIL_LINE" class="-bottom-px" :style="{ left: railLeft(level, depth) }"></span>
              <span v-if="link === 'line'" data-test="stack-line" :class="RAIL_LINE" class="h-4" :style="{ left: railLeft(depth, depth) }"></span>
              <span v-else-if="link === 'elbow'" data-test="stack-elbow" :class="RAIL_LINE" class="h-[50px] w-3.5 border-b-2 rounded-bl-sm" :style="{ left: railLeft(depth - 1, depth) }"></span>

              <div class="flex items-center gap-2 h-5 text-xs text-gray-500 dark:text-zinc-400">
                <span v-if="isEvent(node)" data-test="node-badge" class="shrink-0 text-[9px] font-black uppercase tracking-wider px-1.5 py-0.5 rounded text-violet-700 dark:text-violet-300 bg-violet-100 dark:bg-violet-900/40">{{ node.isStart ? 'Start event' : 'Event' }}</span>
                <template v-else>
                  <span v-if="node.trigger?.targetKind" data-test="node-badge" class="shrink-0 text-[9px] font-black uppercase tracking-wider px-1.5 py-0.5 rounded text-gray-500 dark:text-zinc-400 bg-gray-100 dark:bg-zinc-800">{{ kindOf(node.trigger).makes }}</span>
                  <AgentLogo v-else-if="agentOf(node)" :name="agentOf(node)" :size="18" />
                  <span data-test="node-name" class="min-w-0 truncate">{{ node.label }}</span>
                  <span v-if="(node.step ?? node.trigger)?.status === 'paused'" data-test="node-paused" :title="PAUSED_SINCE_LEFT"
                    class="shrink-0 text-[9px] font-black uppercase tracking-wider px-1.5 py-0.5 rounded text-gray-600 dark:text-zinc-300 bg-gray-100 dark:bg-zinc-800">Paused</span>
                </template>

                <button
                  v-if="node.kind === 'event'"
                  type="button"
                  data-test="step-add"
                  :aria-label="`Add a step to ${node.label}`"
                  @click.stop="openStepFormForNew(node.eventId)"
                  @pointerdown.stop
                  :class="CARD_BUTTON"
                  class="ml-auto -mr-1 pointer-coarse:-mr-3 text-violet-500 dark:text-violet-400 hover:bg-violet-100 dark:hover:bg-violet-900/40">
                  <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><path d="M12 5v14M5 12h14" /></svg>
                </button>
                <span v-else-if="node.kind === 'step'" class="ml-auto -mr-1 pointer-coarse:-mr-3 shrink-0 flex" @click.stop @pointerdown.stop>
                  <button v-if="node.step.emitEventId" type="button" data-test="step-clear" :aria-label="`Stop firing ${eventName(node.step.emitEventId)}`" :class="STEP_BUTTON" @click="clearStepEmit(node.step)"
                          @mouseenter="tooltipStore.show($event, `Clear: stop firing ${eventName(node.step.emitEventId)}`, 'top')" @mouseleave="tooltipStore.hide()">
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M13.181 8.68a4.503 4.503 0 0 1 1.903 6.405m-9.768-2.782L3.56 14.06a4.5 4.5 0 0 0 6.364 6.365l3.129-3.129m5.614-5.615 1.757-1.757a4.5 4.5 0 0 0-6.364-6.365l-4.5 4.5c-.258.26-.479.541-.661.84m1.903 6.405a4.495 4.495 0 0 1-1.242-.88 4.483 4.483 0 0 1-1.062-1.683m6.587 2.345 5.907 5.907m-5.907-5.907L8.898 8.898M2.991 2.99 8.898 8.9" /></svg>
                  </button>
                  <button type="button" data-test="step-edit" :aria-label="`Edit step: ${node.title}`" :class="STEP_BUTTON" @click="openStepFormForEdit(node.step)"
                          @mouseenter="tooltipStore.show($event, 'Edit step', 'top')" @mouseleave="tooltipStore.hide()">
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M16.862 4.487l1.687-1.688a1.875 1.875 0 112.652 2.652L10.582 16.07a4.5 4.5 0 01-1.897 1.13L6 18l.8-2.685a4.5 4.5 0 011.13-1.897l8.932-8.931z" /></svg>
                  </button>
                  <button type="button" data-test="step-delete" :aria-label="`Remove step: ${node.title}`" :class="STEP_BUTTON" class="hover:text-red-500 dark:hover:text-red-400" @click="confirmDeleteStep(node.step)"
                          @mouseenter="tooltipStore.show($event, 'Remove step', 'top')" @mouseleave="tooltipStore.hide()">
                    <svg class="w-3.5 h-3.5" fill="none" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M19 7l-.867 12.142A2 2 0 0116.138 21H7.862a2 2 0 01-1.995-1.858L5 7m5 4v6m4-6v6m1-10V4a1 1 0 00-1-1h-4a1 1 0 00-1 1v3M4 7h16" /></svg>
                  </button>
                </span>
                <!-- Managed on the event, not here: link out rather than
                     offering an edit this view cannot save. -->
                <router-link
                  v-else-if="node.kind === 'global'"
                  :to="`/events/${node.eventId}`"
                  @pointerdown.stop
                  class="ml-auto shrink-0 text-[9px] font-bold uppercase tracking-wider text-gray-400 dark:text-zinc-500 hover:text-gray-700 dark:hover:text-zinc-300 transition-colors">
                  global
                </router-link>
              </div>
              <p
                data-test="node-title"
                class="truncate text-[13px] leading-5 font-semibold"
                :class="isEvent(node) ? 'font-mono text-violet-700 dark:text-violet-300' : 'text-gray-900 dark:text-zinc-100'">{{ isEvent(node) ? node.label : node.title }}</p>
            </div>
          </div>
        </div>

        <p v-if="graph.nodes.length === 1" class="text-xs text-gray-500 dark:text-zinc-400">
          Press + on the event to add the first step of this workflow.
        </p>

        <!-- Warnings -->
        <div v-if="orphanSteps.length || deadEndEvents.length" class="space-y-2">
          <div v-if="orphanSteps.length" class="px-4 py-3 bg-amber-50 dark:bg-amber-500/10 border border-amber-200 dark:border-amber-500/30 rounded-xl">
            <p class="text-[11px] font-bold text-amber-700 dark:text-amber-400 uppercase tracking-widest mb-1">Unreachable steps</p>
            <p class="text-xs text-amber-700/80 dark:text-amber-400/80">
              {{ orphanSteps.length }} step(s) subscribe to an event no run can reach from the start event, so they will never fire.
            </p>
            <div class="mt-2 space-y-1">
              <div v-for="s in orphanSteps" :key="s.id" class="flex items-center gap-2 text-[11px] font-mono text-amber-800 dark:text-amber-300">
                <span>{{ eventName(s.eventId) }} → {{ workspaceName(s.workspaceId) }}</span>
                <button @click="removeStep(s)" class="underline hover:no-underline">remove</button>
              </div>
            </div>
          </div>

          <div v-if="deadEndEvents.length" class="px-4 py-3 bg-gray-50 dark:bg-zinc-900 border border-gray-200 dark:border-zinc-800 rounded-xl">
            <p class="text-[11px] font-bold text-gray-500 dark:text-zinc-400 uppercase tracking-widest mb-1">Dead ends</p>
            <p class="text-xs text-gray-500 dark:text-zinc-400">
              Nothing in this workflow consumes
              <span class="font-mono">{{ deadEndEvents.map(eventName).join(', ') }}</span>.
              That is fine if the run should stop there.
            </p>
          </div>
        </div>
      </template>

      <!-- ── Text mode ── -->
      <template v-else-if="mode === 'text'">
        <div class="space-y-3">
          <div class="flex items-start justify-between gap-4">
            <p class="text-[11px] text-gray-400 dark:text-zinc-500 leading-snug">
              Two spaces per level. Every item is <span class="font-mono">- agent:name</span> or <span class="font-mono">- event:name</span>,
              alternating: an event is consumed by agents, and each agent may emit one event.
            </p>
            <div class="flex items-center gap-2 shrink-0">
              <button
                @click="discardText"
                :disabled="!textDirty || savingText"
                :class="SECONDARY_BUTTON">
                Discard
              </button>
              <button
                data-test="workflow-text-save"
                @click="saveText"
                :disabled="savingText"
                :class="PRIMARY_BUTTON">
                {{ savingText ? 'Saving…' : 'Save' }}
              </button>
            </div>
          </div>

          <div v-if="textClash" data-test="conflict-text">
            <FieldClash code :saved="textClash.text" :mine="text" @keep-mine="keepMyText" @use-saved="useSavedText" />
            <p v-if="textClash.same" :class="HELP" class="mt-1.5">The text reads the same: a step's title or instructions changed, and saving text writes over them.</p>
          </div>

          <textarea
            data-test="workflow-text"
            v-model="text"
            @input="textDirty = true; textError = null"
            spellcheck="false"
            rows="18"
            class="w-full px-3 py-2 text-[12px] font-mono leading-relaxed border rounded-lg bg-white dark:bg-zinc-900 text-gray-900 dark:text-zinc-100 focus:outline-none focus:ring-2 focus:ring-black dark:focus:ring-white transition-all resize-y"
            :class="textError ? 'border-red-400' : 'border-gray-200 dark:border-zinc-700'"></textarea>

          <div v-if="textError" class="px-3 py-2 bg-red-50 dark:bg-red-500/10 border border-red-200 dark:border-red-500/30 rounded-lg">
            <p class="text-[11px] text-red-600 dark:text-red-400">
              <span v-if="textError.line" class="font-bold">Line {{ textError.line }}: </span>{{ textError.message }}
            </p>
          </div>
        </div>
      </template>

      <!-- Runs: the tasks this workflow's runs made -->
      <RunRows v-else title="Runs" help="The tasks this workflow's steps made, newest first." :rows="taskRows" :statuses="TASK_RUN_STATUSES"
        :loading="loadingTasks" :failed="tasksFailed" place-label="Workspace" @retry="loadTasks()">
        <template #empty>
          <p class="text-sm font-semibold text-gray-800 dark:text-zinc-200">No runs yet</p>
          <p class="mt-1 max-w-md text-xs leading-5 text-gray-500 dark:text-zinc-400">
            A run begins when the start event fires; the task each step makes is listed here.
          </p>
        </template>
      </RunRows>
    </div>

    <!-- Step editor. The task template is what the agent is actually asked to
         do, so it is entered rather than generated. -->
    <ModalShell v-if="stepForm" show wide as="form" data-test="step-form" :title="stepForm.mode === 'edit' ? 'Edit step' : 'Add step'" @close="closeStepForm" @submit="saveStepForm">
      <p>When <span class="font-mono text-violet-700 dark:text-violet-300">{{ eventName(stepForm.eventId) }}</span> fires, create this task.</p>

      <FormField v-slot="f" label="Workspace" required>
        <select :id="f.id" v-model="stepForm.workspaceId" data-test="step-workspace" :class="fieldClass()">
          <option value="" disabled>Choose a workspace…</option>
          <option v-for="ws in stepWorkspaces" :key="ws.id" :value="ws.id">{{ ws.name }}</option>
        </select>
        <div v-if="stepElsewhere && 'workspaceId' in stepElsewhere.clashes" data-test="conflict-workspaceId">
          <FieldClash :saved="workspaceName(stepElsewhere.clashes.workspaceId)" :mine="workspaceName(stepForm.workspaceId)"
            @keep-mine="stepElsewhere.keepMine('workspaceId')" @use-saved="stepElsewhere.useSaved('workspaceId')" />
        </div>
      </FormField>

      <FormField v-slot="f" label="Task title" required>
        <input :id="f.id" ref="titleInputRef" v-model="stepForm.title" type="text" placeholder="Update the changelog" :class="fieldClass()" />
        <!-- Only the start event can come from a hook: a later hop is
             published by an agent, which sends no subject. -->
        <div v-if="stepForm.eventId === workflow?.startEventId" class="flex items-center gap-1.5 mt-2">
          <span class="text-[10px] text-gray-400 dark:text-zinc-500">Insert:</span>
          <button
            type="button"
            data-test="step-insert-subject"
            @click="insertSubject"
            @mouseenter="tooltipStore.show($event, 'Replaced with the event\'s one-line subject, such as Jira issue ABC-1234', 'top')"
            @mouseleave="tooltipStore.hide()"
            :class="TOKEN_CHIP">
            {{ TOKEN_SUBJECT }}
          </button>
        </div>
        <div v-if="stepElsewhere && 'title' in stepElsewhere.clashes" data-test="conflict-title">
          <FieldClash :saved="stepElsewhere.clashes.title" :mine="stepForm.title"
            @keep-mine="stepElsewhere.keepMine('title')" @use-saved="stepElsewhere.useSaved('title')" />
        </div>
      </FormField>

      <FormField v-slot="f" label="Instructions">
        <textarea :id="f.id" ref="bodyInputRef" v-model="stepForm.body" rows="5" placeholder="What should the agent do when this fires?" class="font-mono resize-y" :class="fieldClass()"></textarea>
        <div class="flex flex-wrap items-center gap-1.5 mt-2">
          <span class="text-[10px] text-gray-400 dark:text-zinc-500">Insert:</span>
          <button
            type="button"
            data-test="step-insert-payload"
            @click="insertToken(TOKEN_PAYLOAD)"
            @mouseenter="tooltipStore.show($event, 'Replaced with the payload the publisher sent', 'top')"
            @mouseleave="tooltipStore.hide()"
            :class="TOKEN_CHIP">
            {{ TOKEN_PAYLOAD }}
          </button>
          <button
            type="button"
            data-test="step-insert-faq"
            @click="insertToken(TOKEN_FAQ)"
            @mouseenter="tooltipStore.show($event, 'Replaced with the publisher\'s question/answer context', 'top')"
            @mouseleave="tooltipStore.hide()"
            :class="TOKEN_CHIP">
            {{ TOKEN_FAQ }}
          </button>
        </div>
        <div v-if="stepElsewhere && 'body' in stepElsewhere.clashes" data-test="conflict-body">
          <FieldClash :saved="stepElsewhere.clashes.body" :mine="stepForm.body"
            @keep-mine="stepElsewhere.keepMine('body')" @use-saved="stepElsewhere.useSaved('body')" />
        </div>
      </FormField>

      <FormField v-slot="f" label="When the task is completed, fire">
        <select :id="f.id" v-model="stepForm.emitEventId" data-test="step-emit" :class="fieldClass()">
          <option value="">No event</option>
          <option v-for="ev in legalEmitEvents" :key="ev.id" :value="ev.id">{{ ev.name }}</option>
        </select>
        <div v-if="stepElsewhere && 'emitEventId' in stepElsewhere.clashes" data-test="conflict-emitEventId">
          <FieldClash :saved="stepElsewhere.clashes.emitEventId ? eventName(stepElsewhere.clashes.emitEventId) : 'No event'"
            :mine="stepForm.emitEventId ? eventName(stepForm.emitEventId) : 'No event'"
            @keep-mine="stepElsewhere.keepMine('emitEventId')" @use-saved="stepElsewhere.useSaved('emitEventId')" />
        </div>
      </FormField>

      <!-- As the event trigger form has it: YOLO is the agent's alone. One
           row on a phone too, its pills narrowing to fit. -->
      <div>
        <div class="flex gap-x-3 sm:gap-x-10">
          <fieldset class="min-w-0">
            <legend :class="LABEL" class="mb-1.5">Assignee</legend>
            <SegmentedControl uppercase :options="ASSIGNEES" v-model="stepForm.assignee" />
          </fieldset>
          <fieldset v-if="stepForm.assignee === 'agent'" class="min-w-0" aria-describedby="step-yolo-description">
            <legend :class="LABEL" class="mb-1.5">YOLO mode</legend>
            <SegmentedControl uppercase :options="YOLO" v-model="stepForm.allowAllCommands" />
          </fieldset>
        </div>
        <p v-if="stepForm.assignee === 'agent'" id="step-yolo-description" :class="HELP" class="mt-1.5">With YOLO mode on, the agent runs every command without asking you first.</p>
        <div v-if="stepElsewhere && 'assignee' in stepElsewhere.clashes" data-test="conflict-assignee">
          <FieldClash name="Assignee" :saved="assigneeName(stepElsewhere.clashes.assignee)" :mine="assigneeName(stepForm.assignee)"
            @keep-mine="stepElsewhere.keepMine('assignee')" @use-saved="stepElsewhere.useSaved('assignee')" />
        </div>
        <div v-if="stepElsewhere && 'allowAllCommands' in stepElsewhere.clashes" data-test="conflict-allowAllCommands">
          <FieldClash name="YOLO mode" :saved="stepElsewhere.clashes.allowAllCommands ? 'On' : 'Off'" :mine="stepForm.allowAllCommands ? 'On' : 'Off'"
            @keep-mine="stepElsewhere.keepMine('allowAllCommands')" @use-saved="stepElsewhere.useSaved('allowAllCommands')" />
        </div>
      </div>

      <template #footer>
        <button type="button" :class="CANCEL_BUTTON" @click="closeStepForm">Cancel</button>
        <button type="submit" data-test="step-save" :disabled="savingStep" :class="PRIMARY_BUTTON">{{ savingStep ? 'Saving…' : (stepForm.mode === 'edit' ? 'Save' : 'Add step') }}</button>
      </template>
    </ModalShell>

    <DeleteModal
      :show="showDeleteStepModal"
      title="Remove Step"
      :taskTitle="deletingStep ? workspaceName(deletingStep.workspaceId) : ''"
      @close="showDeleteStepModal = false; deletingStep = null"
      @confirm="handleDeleteStep" />

    <WorkflowModal :show="editingWorkflow" :workflow="workflow" :events="events" @close="editingWorkflow = false" @saved="onWorkflowSaved" />

    <DeleteModal
      :show="showDeleteWorkflowModal"
      title="Delete Workflow"
      :taskTitle="workflow?.name ?? ''"
      @close="showDeleteWorkflowModal = false"
      @confirm="handleDeleteWorkflow" />
  </div>
</template>
