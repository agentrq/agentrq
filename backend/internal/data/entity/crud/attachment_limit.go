// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"encoding/base64"
	"fmt"
)

const (
	// DefaultAttachmentMaxMB is the AttachmentMaxMB a server starts with, and
	// MostAttachmentMaxMB the most it may be set to: a file is held in memory
	// several times while it is stored.
	DefaultAttachmentMaxMB = 4
	MostAttachmentMaxMB    = 16

	// RequestMaxBytes is the most any request may be that sends no files, and
	// the least one that does may be held to.
	RequestMaxBytes = 4 << 20
	// attachmentRequestRest is what a request with files has for all else.
	attachmentRequestRest = 1 << 20
)

// AttachmentMaxMB is storage.attachmentMaxMb: the most one file of a task or a
// message may be. A Pano doc's files have a limit of their own.
var AttachmentMaxMB = DefaultAttachmentMaxMB

// AttachmentMaxBytes is AttachmentMaxMB in bytes.
func AttachmentMaxBytes() int { return AttachmentMaxMB << 20 }

// AttachmentRequestMaxBytes is the most a request that sends files may be: the
// largest one as base64, and room for the text. All its files share it.
func AttachmentRequestMaxBytes() int {
	return max(base64.StdEncoding.EncodedLen(AttachmentMaxBytes())+attachmentRequestRest, RequestMaxBytes)
}

const (
	// ErrFilesTooLarge refuses a request over AttachmentRequestMaxBytes.
	ErrFilesTooLarge err = "these files are too large to send in one message: send fewer at once, or smaller ones"
	// ErrLargeFilesBusy asks to try again: others' large files are being stored.
	ErrLargeFilesBusy err = "the server is storing other large files: try again in a minute"
	// ErrAttachmentNotStored says that a file could not be stored, and so
	// nothing was: a message naming a file nobody can open is worse.
	ErrAttachmentNotStored err = "a file could not be stored, so nothing was sent: try again"
	// ErrAttachmentNotBase64 refuses a file whose data cannot be read.
	ErrAttachmentNotBase64 err = "a file's data is not base64"
	// ErrRequestCutShort refuses one that did not arrive whole, or in time.
	ErrRequestCutShort err = "the request did not arrive whole: check the connection and send it again"
)

// AttachmentTooLargeError refuses a file over AttachmentMaxBytes.
type AttachmentTooLargeError struct {
	Name string
	Size int64
}

func (e *AttachmentTooLargeError) Error() string {
	// Rounded up, or one just over would read as the limit itself.
	tenths := (e.Size*10 + 1<<20 - 1) >> 20
	name := "the file"
	if e.Name != "" {
		name = fmt.Sprintf("%q", e.Name)
	}
	return fmt.Sprintf("%s is %d.%d MB, and a file may be at most %d MB on this server: send a smaller one", name, tenths/10, tenths%10, AttachmentMaxMB)
}
