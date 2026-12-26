// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onForgetPerson } from '../utils/personState';
import { getGitHubConnection, getGitLabConnection } from '../api';

// The hosts a git sync can push to: those whose app an admin turned on, the
// GitHub App and the GitLab app. Read once and shared; a failed read is
// tried again by the next caller.
let pending = null;
onForgetPerson(() => { pending = null; });

/** { github, gitlab }: whether the server can push to each. */
export function gitHosts() {
  pending ??= Promise.all([getGitHubConnection().catch(() => null), getGitLabConnection().catch(() => null)])
    .then(([gh, gl]) => {
      const hosts = { github: !!gh?.enabled, gitlab: !!gl?.enabled };
      if (!gh || !gl) pending = null;
      return hosts;
    });
  return pending;
}

/** Forgets what was read, for a test. */
export function resetGitHosts() {
  pending = null;
}
