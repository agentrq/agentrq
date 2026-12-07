// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, ref } from 'vue';
import { MAX_ISSUE_URL, issueBody, issueKind, issueUrl, switchedDescription } from '../utils/githubIssue';

const ISSUE_KIND_DEFAULT = 'bug';

/**
 * The state of the Report an issue dialog: the kind, title and description,
 * and the GitHub link they make.
 *
 * @param {{ version: string, platform: () => string }} options
 */
export function useIssueReport({ version, platform }) {
  const kind = ref(ISSUE_KIND_DEFAULT);
  const title = ref('');
  const description = ref(issueKind(ISSUE_KIND_DEFAULT).template);

  function setKind(value) {
    description.value = switchedDescription(description.value, kind.value, value);
    kind.value = value;
  }

  const url = computed(() => issueUrl({
    title: title.value,
    label: kind.value,
    body: issueBody({ description: description.value, version, platform: platform() }),
  }));
  const tooLong = computed(() => url.value.length > MAX_ISSUE_URL);
  const canSubmit = computed(() => title.value.trim() !== '' && !tooLong.value);

  function reset() {
    kind.value = ISSUE_KIND_DEFAULT;
    title.value = '';
    description.value = issueKind(ISSUE_KIND_DEFAULT).template;
  }

  return { kind, title, description, setKind, url, tooLong, canSubmit, reset };
}
