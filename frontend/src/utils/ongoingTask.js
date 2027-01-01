// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// The toast link to the task a refused start names, and null for any other
// error.
export function ongoingTaskLink(error) {
  const task = error?.ongoingTask;
  return task ? { taskId: task.id, workspaceId: task.workspaceId, label: 'View the ongoing task' } : null;
}
