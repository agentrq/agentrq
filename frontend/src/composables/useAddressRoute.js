// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { computed, h, inject, provide, shallowRef } from 'vue';
import { routeLocationKey, useRoute, useRouter } from 'vue-router';
import { shellParts } from '../shellParts';

const ADDRESS = Symbol('address');

/**
 * The route for the shell, which is drawn before the first page's files have
 * loaded, when the router still says '/'.
 *
 * `address` is the route on screen, and until there is one, the page being
 * opened. `undecided` is whether that page is not known yet: the home page,
 * until the shell parts have said where it leads, such as to a team.
 */
export function useAddressRoute() {
  const route = useRoute();
  const router = useRouter();
  const opening = shallowRef(null);
  // After every guard of app.js, so past their redirects. A sign-in page is
  // drawn without the shell.
  router.beforeEach((to) => {
    if (!route.matched.length && !to.meta.public) opening.value = to;
  });
  const at = computed(() => (route.matched.length ? route : opening.value ?? router.resolve(router.options.history.location)));
  const address = new Proxy({}, { get: (_, key) => at.value[key] });
  const undecided = computed(() => !route.matched.length && !opening.value && at.value.path === '/' && shellParts().some((p) => p.landing));
  provide(ADDRESS, address);
  return { address, undecided };
}

/** Draws `is`, an add-on's part of the shell, whose useRoute() is the shell's address. */
export const ShellPart = {
  name: 'ShellPart',
  inheritAttrs: false,
  props: { is: { type: [Object, Function], required: true } },
  setup(props, { attrs }) {
    if (!useRoute().matched.length) provide(routeLocationKey, inject(ADDRESS));
    return () => h(props.is, attrs);
  },
};
