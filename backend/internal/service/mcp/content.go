// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"encoding/json"
	"fmt"
)

// Content is a block of a tool result or a prompt message: text, or an image
// a shared site's page tool returned.
type Content interface {
	MarshalJSON() ([]byte, error)
	isContent()
}

// TextContent is a text block.
type TextContent struct {
	Text        string
	Meta        Meta
	Annotations *Annotations
}

func (*TextContent) isContent() {}

// MarshalJSON always writes "text", which the protocol requires even when
// empty.
func (c *TextContent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type        string       `json:"type"`
		Text        string       `json:"text"`
		Meta        Meta         `json:"_meta,omitempty"`
		Annotations *Annotations `json:"annotations,omitempty"`
	}{"text", c.Text, c.Meta, c.Annotations})
}

// ImageContent is an image block, which the servers here send but never read
// back. Data is the image, base64-encoded, as the protocol carries it.
type ImageContent struct {
	Data        string
	MIMEType    string
	Meta        Meta
	Annotations *Annotations
}

func (*ImageContent) isContent() {}

func (c *ImageContent) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		Type        string       `json:"type"`
		Data        string       `json:"data"`
		MIMEType    string       `json:"mimeType"`
		Meta        Meta         `json:"_meta,omitempty"`
		Annotations *Annotations `json:"annotations,omitempty"`
	}{"image", c.Data, c.MIMEType, c.Meta, c.Annotations})
}

// wireContent is a content block as read off the wire.
type wireContent struct {
	Type        string       `json:"type"`
	Text        string       `json:"text"`
	Meta        Meta         `json:"_meta,omitempty"`
	Annotations *Annotations `json:"annotations,omitempty"`
}

// contentFromWire reads a text block back. Images are only ever sent.
func contentFromWire(w *wireContent) (Content, error) {
	if w == nil {
		return nil, fmt.Errorf("nil content")
	}
	if w.Type != "text" {
		return nil, fmt.Errorf("unrecognized content type %q", w.Type)
	}
	return &TextContent{Text: w.Text, Meta: w.Meta, Annotations: w.Annotations}, nil
}

func contentsFromWire(ws []*wireContent) ([]Content, error) {
	var out []Content
	for _, w := range ws {
		c, err := contentFromWire(w)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
