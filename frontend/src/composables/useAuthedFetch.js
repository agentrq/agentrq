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
 * - **And only on the account the page shows.** A page refused because the
 *   session is on another account renews once too, as a renewal that raced
 *   with a switch can leave the wrong one; if it still is not the page's, the
 *   refusal stands.
 */

import { ANOTHER_ACCOUNT, refusal, refusalOf, renewedForThisPage } from '../utils/pageAccount';
import { lastShown, stillTheirs } from '../utils/personState';

// One lock for every tab, so no renewal answers after a switch of account that
// went out later and puts the old one back.
const SESSION_LOCK = 'agentrq:session'
/** How long another tab's hung renewal is waited for. */
export const LOCK_WAIT_MS = 10000

async function inTurn(locks, run) {
  if (!locks) return run()
  let ran = false
  try {
    return await locks.request(SESSION_LOCK, { signal: AbortSignal.timeout(LOCK_WAIT_MS) }, () => {
      ran = true
      return run()
    })
  } catch (err) {
    // Not granted: a page that may not use them, or one waited too long for.
    if (ran) throw err
    return run()
  }
}

// Pages read a 409 as their own conflict, a note saved over or a card already
// answered: a refusal for the account reaches them under a status none reads.
const MISDIRECTED = 421

const misdirected = (res) => (refusalOf(res) === ANOTHER_ACCOUNT
  ? new Response(res.body, { status: MISDIRECTED, headers: res.headers })
  : res)

const unavailable = () => new Response(
  JSON.stringify({ error: { message: 'the session could not be renewed, try again shortly', code: 503 } }),
  { status: 503, headers: { 'Content-Type': 'application/json' } },
);

/**
 * @param {object} deps
 * @param {typeof fetch} deps.fetchImpl
 * @param {string} deps.refreshUrl  the endpoint that swaps a refresh cookie for a session
 * @param {() => void} [deps.onSessionEnded]  the server refused to renew it
 * @param {LockManager} [deps.locks]  the browser's, where it has one
 */
export function createAuthedFetch({ fetchImpl, refreshUrl, onSessionEnded = () => {}, locks = globalThis.navigator?.locks }) {
  /** The refresh in progress, shared by everyone who hit a 401 at once. */
  let inFlight = null;
  /** How many refreshes have ended, and what the last one answered. */
  let ended = 0;
  let answer = null;

  function refreshOnce(after) {
    if (!inFlight) {
      const post = () => inTurn(locks, () => fetchImpl(refreshUrl, { method: 'POST' }))
      inFlight = (after ? after.then(post) : post())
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

  // A refusal the person can do nothing about by renewing is shown at once.
  function noteRefusal(res) {
    const reason = refusalOf(res);
    if (reason && reason !== ANOTHER_ACCOUNT) refusal.value = reason;
    return res;
  }

  const authedFetch = async (input, init) => misdirected(await send(input, init))

  async function send(input, init) {
    const writer = init?.method && init.method !== 'GET' ? lastShown.person : null;
    const endedBefore = ended;
    const res = noteRefusal(await fetchImpl(input, init));
    const elsewhere = refusalOf(res) === ANOTHER_ACCOUNT;
    if (res?.status !== 401 && !elsewhere) return res;

    // Refreshing the refresh call would be a loop with extra steps.
    if (input === refreshUrl) return res;
    // Renewing for it did not help the first time.
    if (elsewhere && refusal.value) return res;

    const refreshed = ended === endedBefore ? await refreshOnce() : answer;
    // Not renewed, as the account is no longer the person's to work on.
    if (refusalOf(refreshed)) {
      refusal.value = refusalOf(refreshed);
      return res;
    }
    if (refreshed?.ok && await renewedForThisPage(refreshed)) {
      if (!stillTheirs(writer)) return res;
      const replayed = noteRefusal(await fetchImpl(input, init));
      if (refusalOf(replayed)) refusal.value = refusalOf(replayed);
      return replayed;
    }
    // Renewed on another account, or no answer about it: not replayed.
    if (refreshed?.ok || elsewhere) {
      refusal.value = ANOTHER_ACCOUNT;
      return res;
    }
    // Only a 401 ends the session: the callers then forget the person. Each
    // gets a body of its own.
    if (refreshed?.status === 401) return res;
    return refreshed?.status === 503 ? refreshed.clone() : unavailable();
  }

  /**
   * Runs `change`, a switch of account, where a renewal would be: one that went
   * out before it and answered after would put the session back. The renewal
   * that follows it leaves the session on the new account.
   */
  authedFetch.switching = async (change) => {
    while (inFlight) await inFlight;
    const changed = inTurn(locks, change);
    const renewed = refreshOnce(changed.then(() => {}, () => {}));
    try {
      return await changed;
    } finally {
      await renewed;
    }
  };

  return authedFetch;
}
