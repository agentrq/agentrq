// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The entry of drawers/mermaid.js, the script mermaid.html loads (drawers.vite.js).
import { serveDrawer } from './frame.js';
import * as drawer from './mermaid.js';
import { enablePanZoom } from './panZoom.js';

serveDrawer(drawer.draw);
// A diagram is often too wide to read at the width of a phone.
enablePanZoom();
