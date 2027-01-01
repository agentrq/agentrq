// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: Apache-2.0

package secret

// syncFolder does nothing: Windows cannot sync a folder.
func syncFolder(string) error { return nil }
