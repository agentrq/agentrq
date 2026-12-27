// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { h } from 'vue';

// Runs of the letters that are written right to left.
const RTL = /([\u0590-\u08FF\uFB1D-\uFDFF\uFE70-\uFEFF\u{10800}-\u{10FFF}\u{1E800}-\u{1EFFF}]+)/u;

/**
 * Code to be read before it is allowed, as text. Each right to left word is
 * isolated, or two of them would be drawn in each other's place: `cp a b`
 * reading as `cp b a`.
 */
export default function CodeText({ text }) {
  return text.split(RTL).map((part, i) => (i % 2 ? h('bdi', part) : part));
}
CodeText.props = { text: { type: String, required: true } };
