// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/**
 * A fetch that renews an expired session instead of dropping the user at the
 * login screen.
 *
 * The access token is short-lived by design; the refresh cookie behind it is
 * not. So a 401 is usually not "you are signed out", it is "that token aged
 * out" — worth one attempt to renew before believing it.
 *
 * Two rules do most of the work here:
 *
 * - **One refresh, not one per request.** The app fires several requests at
 *   once, so an expired token produces a burst of simultaneous 401s. Without
 *   sharing the attempt, each would start its own refresh, and each would
 *   rotate the cookie out from under the others — turning one expiry into a
 *   race that can sign the user out. A 401 that arrives after the refresh has
 *   ended, to a request sent before that, takes its answer too.
 * - **Exactly one retry.** If the replay also fails, that is a real 401 and it
 *   is passed through. Retrying again would loop against a server that is
 *   simply saying no.
 * - **A write is replayed only for whoever made it.** Somebody else may have
 *   signed in from another tab meanwhile, and the renewed session is theirs.
 */

import { lastShown, stillTheirs } from '../utils/personState';

const unavailable = () => new Response(
  JSON.stringify({ error: { message: 'the session could not be renewed, try again shortly', code: 503 } }),
  { status: 503, headers: { 'Content-Type': 'application/json' } },
);

/**
 * @param {object} deps
 * @param {typeof fetch} deps.fetchImpl
 * @param {string} deps.refreshUrl  the endpoint that swaps a refresh cookie for a session
 * @param {() => void} [deps.onSessionEnded]  the server refused to renew it
 */
export function createAuthedFetch({ fetchImpl, refreshUrl, onSessionEnded = () => {} }) {
  /** The refresh in progress, shared by everyone who hit a 401 at once. */
  let inFlight = null;
  /** How many refreshes have ended, and what the last one answered. */
  let ended = 0;
  let answer = null;

  function refreshOnce() {
    if (!inFlight) {
      inFlight = fetchImpl(refreshUrl, { method: 'POST' })
        .then((res) => {
          // Refused, not failed: the server has ended the session.
          if (res?.status === 401) onSessionEnded();
          return res;
        })
        // A refresh that cannot even be attempted is a failed refresh, not an
        // error to propagate: the caller still has its original 401 to return.
        .catch(() => null)
        .then((res) => {
          ended += 1;
          answer = res;
          inFlight = null;
          return res;
        });
    }
    return inFlight;
  }

  return async function authedFetch(input, init) {
    const writer = init?.method && init.method !== 'GET' ? lastShown.person : null;
    const endedBefore = ended;
    const res = await fetchImpl(input, init);
    if (res?.status !== 401) return res;

    // Refreshing the refresh call would be a loop with extra steps.
    if (input === refreshUrl) return res;

    const refreshed = ended === endedBefore ? await refreshOnce() : answer;
    if (refreshed?.ok) return stillTheirs(writer) ? fetchImpl(input, init) : res;
    // Only a 401 ends the session: the callers then forget the person. Each
    // gets a body of its own.
    if (refreshed?.status === 401) return res;
    return refreshed?.status === 503 ? refreshed.clone() : unavailable();
  };
}
