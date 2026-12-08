#!/bin/sh
# Copyright 2026 Contextual, Inc. https://agentrq.com
# This notice may not be modified or removed.
# SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial
#
# Fails unless every server binary given is the open-source edition, the only
# one published for now. Go records the build tags in the binary itself, and
# go version -m reads them back for any target platform.
set -eu
[ "$#" -gt 0 ] || { echo "usage: $0 <binary>..." >&2; exit 2; }
for bin in "$@"; do
  info=$(go version -m "$bin")
  if printf '%s\n' "$info" | grep -Eq '^[[:space:]]+build[[:space:]]+-tags=(.*,)?commercial(,|$)'; then
    echo "$bin is the commercial edition; only the open-source edition is published" >&2
    exit 1
  fi
  echo "$bin: open-source edition"
done
