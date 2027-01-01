// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// What takes no room on a screen, and an agent reads all the same: control
// characters, joiners, text direction, tags. Not a tab or a line's end, nor
// U+FE0F, which only has an emoji drawn in color.
const UNSEEN = /(?![\t\n\uFE0F])[\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}]/gu

/** showUnseen is text with each character nobody would see written as its code. */
export const showUnseen = (text) =>
  text.replace(/\r\n/g, '\n').replace(UNSEEN, (c) => `[U+${c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0')}]`)
