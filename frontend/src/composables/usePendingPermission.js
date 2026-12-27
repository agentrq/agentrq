// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { sendPermissionVerdict } from '../api';

// The message with the newest permission request a task still waits on, undefined
// for none. One that was closed is no longer to be answered.
export function pendingCard(task) {
  return (task.messages || []).findLast(
    (m) => m.metadata?.type === 'permission_request' && m.metadata.status === 'pending'
  );
}

// That request as { messageId, requestId }, null for none.
export function pendingPermission(task) {
  const card = pendingCard(task);
  if (!card) return null;
  return { messageId: card.id, requestId: card.metadata.requestId ?? card.metadata.request_id };
}

// Answers it from a list or a board, where PermissionAnswer shows it.
export async function answerPendingPermission(task, behavior) {
  const card = pendingPermission(task);
  if (!card) throw new Error('No pending permission request found');
  await sendPermissionVerdict(task.workspaceId, task.id, card.requestId, behavior, card.messageId);
}
