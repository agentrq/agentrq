// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

import { defineStore } from 'pinia'

// How the tip sits against its point, by position; 'right' is the default.
const TRANSFORMS = {
  top: 'translate(-50%, -100%)',
  bottom: 'translateX(-50%)',
  left: 'translate(-100%, -50%)',
};

export const useTooltipStore = defineStore('tooltip', {
  state: () => ({
    visible: false,
    text: '',
    style: { top: '0px', left: '0px' }
  }),
  actions: {
    show(event, text, position = 'right') {
      const rect = event.currentTarget.getBoundingClientRect();
      
      let top = 0;
      let left = 0;

      if (position === 'bottom') {
        top = rect.bottom + 8;
        left = rect.left + (rect.width / 2);
      } else if (position === 'top') {
        top = rect.top - 8;
        left = rect.left + (rect.width / 2);
      } else if (position === 'left') {
        // For what sits at a row's right end, where a tip beside or centered
        // over it would run off the window.
        top = rect.top + (rect.height / 2);
        left = rect.left - 12;
      } else {
        // default 'right'
        top = rect.top + (rect.height / 2);
        left = rect.right + 12;
      }

      this.visible = true;
      this.text = text;
      this.style = {
        top: `${top}px`,
        left: `${left}px`,
        transform: TRANSFORMS[position] || 'translateY(-50%)'
      };
    },
    hide() {
      this.visible = false;
    }
  }
})
