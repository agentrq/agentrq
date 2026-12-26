// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { addOnShellParts } from './addons';
import { onForgetPerson } from './utils/personState';

/**
 * Shell parts: what is added to the app's shell, by an add-on (its `shell`
 * and `pages`, see src/addons.js) or by core's own code. A part is
 *   name
 *   addOn             the add-on it is of: shown only while that is on
 *                     (core's own parts have none)
 *   pages             top-level route records, such as /team/new. One with
 *                     meta.public renders signed out
 *   signInPaths       its public pages a sign-in happens on, so the shell
 *                     reopens its streams on leaving one
 *   switcher          a component under the sidebar's logo, given
 *                     `collapsed`, such as the Me | Team switch
 *   landing(to, from) a router guard before each page: a location to go to
 *                     instead, or undefined
 *   visited(to)       after each page opened
 *   signedIn()        once the user is signed in, and when a browser agent
 *                     changes something
 *   forgetPerson({ gone })
 *                     when the person signs out, their session ends or another
 *                     signs in: drop what it keeps of theirs in memory and in
 *                     sessionStorage. What they chose, in localStorage, only
 *                     when `gone`: not when their session ended, as they may be
 *                     back, nor when another tab says so, as it may be the next
 *                     person's by then. Also of an add-on that is off; safe to
 *                     repeat.
 * A page mode's own sidebar and bar are its parts (pageModes.js).
 */
const parts = [];

/** Adds shell parts; one of a name already there is ignored. */
export function addShellParts(list) {
  for (const p of list) {
    if (!parts.some((x) => x.name === p.name)) parts.push(p);
  }
}

// The bundled add-ons' parts, read once they are first asked for: an
// add-on's own modules may import this one.
let addOnPartsRead = false;

/** The shell parts: core's own, then the bundled add-ons'. */
export function shellParts() {
  if (!addOnPartsRead) {
    addOnPartsRead = true;
    addShellParts(addOnShellParts());
  }
  return parts;
}

/** The parts shown to a user whose server has the add-ons named `on`. */
export const shellPartsOn = (on = []) => shellParts().filter((p) => !p.addOn || on.includes(p.addOn));

/** Every part's pages. */
export const shellPageRoutes = () => shellParts().flatMap((p) => p.pages || []);

/** Every part's sign-in pages. */
export const shellSignInPaths = () => shellParts().flatMap((p) => p.signInPaths || []);

/** Every part drops what it keeps of the person; `gone` as for forgetPersonState. */
export function forgetInParts({ gone }) {
  for (const p of shellParts()) {
    try {
      p.forgetPerson?.({ gone });
    } catch (err) {
      // One part's failure must not leave the others', or the sign-out, undone.
      console.error(`Forgetting in ${p.name} failed:`, err);
    }
  }
}

onForgetPerson(forgetInParts);
