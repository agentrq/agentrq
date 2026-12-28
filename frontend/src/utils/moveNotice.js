// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// What to say once a task has moved: an agent that cannot be stopped may still
// be in its turn, and is said so, as a Stop says it.
export const moveNotice = (moved) => moved?.turnGoesOn
  ? 'Task moved. This agent cannot be stopped, so a turn still running goes on; it is refused anything more for this task.'
  : 'Task moved';
