# AgentRQ Frontend Design System

This document outlines the core design principles and UI patterns to ensure consistency across the AgentRQ application.

## 1. General Aesthetic

- **Minimalist & High-Density**: Prioritize information and architectural clarity over decorative elements.
- **Flatter Design**: No elevation (drop shadows) on cards or buttons (except for subtle shadow-sm on parent containers).

## 2. Colors

- **Main Background**: `bg-zinc-50` (soft off-white for structural depth).
- **Workspace Canvas**: `bg-white` (pure white for the main interaction areas).
- **Text Primary**: `text-gray-900` or `text-black` for headers.
- **Text Secondary**: `text-gray-500` or `text-gray-400` for meta-info and descriptions.
- **Borders**: `border-gray-100` or `border-gray-200` for architectural separation.

## 3. Topography & Components

- **Main Action Buttons**:
  - Rounding: `rounded-sm` (sharp and disciplined; the shared `BUTTON` token sets it, so change it there).
  - Font Size: `text-[11px]` font-black uppercase tracking-widest.
  - Colors: `bg-black` for primary, `bg-white` with `border-gray-200` for secondary.
- **A page's "+ New / + Add" button is `PageActionButton.vue`** (New Task's look), never a hand-rolled one; a test fails on a copy.
- **A primary button is a `formStyles` token** (`PRIMARY_BUTTON`, `CHAT_PRIMARY_BUTTON` in the chat and feeds, `COMPACT_PRIMARY_BUTTON`), never a copied black class string; a test fails on one.
- **Either/or and tab switches are `SegmentedControl.vue`**, never a row of styled buttons.
- **A page's title row is shared parts, all 32px**: `ToolbarIconButton.vue` (icon-only buttons), `ToolbarDivider.vue`, `TaskViewSwitcher.vue` (task lists and the board), `ItemPicker.vue`, `PageActionButton.vue`. A test fails on a hand-rolled icon button or divider.
- **A list of tasks is `ListGroup.vue` sections of `WorkspaceTaskRow.vue`**, sorted into them by `useTaskGroups.js`, on every page that has one. What answers a row is `AnswerIcons.vue`.
- **A settings page's sidebar is `SettingsTabs.vue`**, and its fields, labels and buttons come from `utils/formStyles.js`; a test fails on the old grey field or a copied tab.
- **A page of settings is `SettingsPanel.vue`**, one bordered panel with Cancel and Save always at its bottom edge, holding `SettingsCategory.vue` groups of `SettingRow.vue`; an entry of a list is a `SettingsEntry.vue`, one line that opens in place; a number is a `NumberField.vue`, and `WrongFields.vue` in the bar links to what a save was refused for. No card inside the panel. Colours there are `ink`, `quiet` and `line`, light and dark in one name.
- **A page waits behind `LoadingState.vue`**, saying "Loading…", and **a count is `COUNT_BADGE`** (`ALERT_BADGE` when it asks for action) from `formStyles.js`; a test fails on a hand-rolled spinner, pill or hover shadow.
- **Cards**:
  - Rounding: `rounded-xl`.
  - Border: `border-gray-100` (subtle definition).
  - No Hover-Lift: Do not use `hover:-translate-y-*` or shadow increases on hover. Use border color shifts (`hover:border-gray-200`) or subtle background changes instead.
- **Overall Container**:
  - Main component wrapper should use `rounded-xl` with a `border-gray-200`.

## 4. Layout

- **Centering**: The Login page must be perfectly centered on the screen.
- **Dashboard Alignment**: Workspace-specific pages use left-aligned, high-density layouts.
- **Paddings**: The content area inside the rounded container is padded once, in `App.vue` (`px-2 pt-4 pb-6 md:px-0 md:pt-[2.5px] md:pb-4`); pages add only their own `px-4` header/section padding, which is the whole 16px side inset on a wide window. With a header of `px-4 py-2` whose first row is 32px tall, the title is on the line of the sidebar's arrow; a row of another height, or a link above the title, takes it off (`qa/tests/sidebar-line.spec.js`). A side padding there doubles it. Keep the phone `pb-6`: it is part of the clearance above the floating Menu pill.

## 5. Dialogs & Interactions

- **No Native Modals**: Never use browser `confirm()` or `alert()`.
- **Every dialog is `ModalShell.vue`**: backdrop, title, ✕, Escape and the footer band. A test fails on a hand-built overlay.
- **Custom Deletion Flow**: Always use the branded `DeleteModal.vue` component for destructive actions like purging workspaces or deleting tasks.
- **Two danger buttons**: `DANGER_BUTTON` (solid red) for the confirm of what cannot be undone, `QUIET_DANGER_BUTTON` / `CHAT_DANGER_BUTTON` (red words on a red edge) for the button that asks first. A test fails on a red button written by hand.
- **A menu with a field in it is placed by `useAnchoredMenu`**, never by `fixed bottom-*`: iOS opens its keyboard over the page without resizing it, and the menu is under it.
- **Toast Notifications**: Use the global `useToasts` system for all mission-critical feedback (Success/Error/Info).

## 6. API Data Conventions

- **Naming**: All API data properties must use `camelCase` (e.g., `workspaceId`, `createdAt`).
- **Standard**: Strictly avoid using `snake_case` for any data received from or sent to the backend.

## 7. Application Bootstrap

- **One route table**: routes, the auth guard, the `v-click-outside` directive and the pinia
  setup all live in `src/app.js`, exported as `createAgentRQApp({ history, platform })`.
  `src/main.js` is a thin bootstrap that calls it.
- **Never add a route anywhere else.** The desktop app is native Rust and runs none of this
  code, but its tests compare its own routes with this table, so a route added elsewhere is
  one nobody there learns of.
- **`usePlatformStore().isDesktop` is true in no current app.** It is left from the desktop
  app that ran this code, and the native one is still compared with it. Build nothing new on
  it: a desktop feature goes in agentrq/agentrq-desktop
  (see [the desktop note](../docs/agents/desktop.md)).
- **Browser-only concerns** — the base path the backend injects, the service worker — belong
  in `src/main.js`, not in the shared factory, which agentrq-desktop's comparisons start too.
