// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

/** The build's own images and fonts, kept from the first time each is shown. */
export const SHOWN_ASSET_CACHE = 'shown-assets'

/** Only the build's `assets/` under the worker's scope: its names never go stale. */
export function isShownAsset(href, scope) {
  return href.startsWith(new URL('assets/', scope).href) && /\.(?:png|woff2)$/.test(href)
}
