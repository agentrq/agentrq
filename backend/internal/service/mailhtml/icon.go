// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mailhtml

import (
	_ "embed"
	"encoding/base64"
	"strings"
)

// IconID is the Content-ID the header shows the icon by: it goes inside the
// email, so no server learns who opened it.
const IconID = "icon@agentrq"

// Icon is frontend/public/favicon.svg as a PNG of 84 px, three times the size
// it is shown at.
//
//go:embed icon.png
var Icon []byte

// InPage is html for a web page, where nothing is at a Content-ID: the icon is
// written into it. An email cannot have it so, as Gmail drops such an image.
func InPage(html string) string {
	return strings.Replace(html, `src="cid:`+IconID+`"`, `src="data:image/png;base64,`+base64.StdEncoding.EncodeToString(Icon)+`"`, 1)
}
