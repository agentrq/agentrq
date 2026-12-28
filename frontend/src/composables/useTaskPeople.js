// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, ref, watch } from 'vue';
import { fetchUser, getTaskPeople } from '../api';

/** What stands for the name of a person whose account was deleted. */
export const FORMER_MEMBER = 'Former member';

/**
 * Names the other people a task names. An add-on can let several people work in
 * one account: a message, an answer, a status change and a task then carry the
 * person's id. Names are asked for only once a task holds someone else's, so a
 * page of one's own work looks, and asks, as it does with one person.
 *
 * @param {import('vue').Ref<object|null>} task
 * @param {import('vue').Ref<object[]>} transitions the task's status changes
 * @param {object} [shown] how the task is shown
 * @param {import('vue').Ref<boolean>} [shown.inMode] in a page mode, where the
 * task is another account's and only its owner can be named
 * @param {import('vue').Ref<{userId: string, name: string, picture: string}|null>} [shown.owner]
 */
export function useTaskPeople(task, transitions, { inMode, owner } = {}) {
  const me = ref(null);
  const people = ref({});
  Promise.resolve(fetchUser()).then((user) => { me.value = user ?? null; }).catch(() => {});

  const others = computed(() => {
    if (!me.value?.id) return [];
    const ids = [
      task.value?.createdByUserId,
      ...(task.value?.messages ?? []).map((m) => m.byUserId),
      ...transitions.value.map((t) => t.byUserId),
    ];
    return [...new Set(ids.filter((id) => id && id !== me.value.id))].sort();
  });

  // Watched with the task's id, so a read that failed is made again on the next.
  watch(() => `${task.value?.id} ${others.value.join()}`, async () => {
    if (inMode?.value || !others.value.some((id) => !people.value[id])) return;
    try {
      const res = await getTaskPeople(task.value.workspaceId, task.value.id);
      people.value = { ...people.value, ...Object.fromEntries(res.people.map((p) => [p.id, p])) };
    } catch {
      // Unnamed until the task names someone new: its history reads without names.
    }
  }, { immediate: true });

  /**
   * Who id is, when it is someone else: null for the signed-in person and for
   * no id. Until their name is read they are a member.
   */
  function otherPerson(id) {
    if (!id || !me.value?.id || id === me.value.id) return null;
    const p = inMode?.value
      ? (owner?.value?.userId === id ? owner.value : null)
      : people.value[id];
    return { name: p?.former ? FORMER_MEMBER : p?.name || 'Member', picture: p?.picture || '' };
  }

  // Who created the task, said once it names anyone but the signed-in person.
  const creator = computed(() => {
    const id = task.value?.createdByUserId;
    if (!id || !others.value.length) return null;
    const other = otherPerson(id);
    if (other) return { ...other, label: other.name };
    return { name: me.value.name, picture: me.value.picture, label: 'you' };
  });

  return { otherPerson, creator };
}
