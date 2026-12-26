// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * The service worker's caches of what the server answered someone, emptied
 * when they are forgotten. The attachments' is first.
 */
export const PERSON_CACHES = ['attachment-cache', 'api-cache']

/**
 * There while a session the server ended has left this browser subscribed to
 * push: the service worker then shows no content, until the same person signs
 * in again. Anybody else signing in, or signing out, unsubscribes.
 */
export const PUSH_LAPSED_CACHE = 'agentrq-push-lapsed'

/**
 * There until the push service has dropped a subscription that must go, as it
 * is somebody else's now: the service worker shows no content meanwhile, and
 * every sign-in tries again.
 */
export const PUSH_DROP_CACHE = 'agentrq-push-drop'
