// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { onForgetPerson, personEpoch } from '../utils/personState';
import { ref } from 'vue';

import { getGitLabConnection } from '../api';
import { DEFAULT_GITLAB_HOST } from './useSkills';

// The server's GitLab host, asked once: it changes only when the server
// restarts.
const host = ref(DEFAULT_GITLAB_HOST);
let asked = null;
onForgetPerson(() => resetGitLabHost());

/** The GitLab host links to import skills from may name, as a ref. */
export function useGitLabHost() {
  if (!asked) {
    const epoch = personEpoch();
    asked = getGitLabConnection()
      .then((rs) => {
        // Asked for the last person, it is not the next one's.
        if (epoch !== personEpoch()) return;
        host.value = rs?.host || DEFAULT_GITLAB_HOST;
      })
      .catch(() => {
        // The hint falls back to gitlab.com; ask again next time.
        asked = null;
      });
  }
  return host;
}

/** Forgets the answer, for tests. */
export function resetGitLabHost() {
  asked = null;
  host.value = DEFAULT_GITLAB_HOST;
}
