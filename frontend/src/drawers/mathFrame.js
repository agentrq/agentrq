// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The entry of drawers/math.js, the script math.html loads (drawers.vite.js).
import { serveDrawer } from './frame.js';
import * as drawer from './math.js';

drawer.setup(document);
serveDrawer(drawer.draw);
