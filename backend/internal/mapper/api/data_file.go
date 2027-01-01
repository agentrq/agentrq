// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"time"
	"unicode/utf16"

	"github.com/gofiber/fiber/v3"

	"github.com/agentrq/agentrq/backend/addon"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	view "github.com/agentrq/agentrq/backend/internal/data/view/api"
)

// FromHTTPRequestToDataFileRequestEntity names the file of an add-on's kind a
// request is about, nil when what it is of is no id. Who asks is the handler's
// to say.
func FromHTTPRequestToDataFileRequestEntity(c fiber.Ctx) *entity.DataFileRequest {
	of, kind := importID(c.Query("of")), c.Params("kind")
	if of < 0 || kind == addon.AccountFileKind {
		return nil
	}
	return &entity.DataFileRequest{Kind: kind, Of: of}
}

// DataFileWriter writes an add-on's file, gzipped, as its data comes, and keeps
// none of it: an entity.DataFileOut.
type DataFileWriter struct {
	gz   *gzip.Writer
	sum  hash.Hash
	sent countingWriter
	// data is how much of the data was written.
	data int
	// list is the one being written, and names what was written already.
	list    string
	names   map[string]bool
	records map[string]int
}

type countingWriter struct {
	w io.Writer
	n int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

// NewDataFileWriter returns one that writes to w.
func NewDataFileWriter(w io.Writer) *DataFileWriter {
	x := &DataFileWriter{sum: sha256.New(), names: map[string]bool{}, records: map[string]int{}}
	x.sent.w = io.MultiWriter(w, x.sum)
	x.gz = gzip.NewWriter(&x.sent)
	return x
}

func (x *DataFileWriter) put(parts ...[]byte) error {
	for _, b := range parts {
		n, err := x.gz.Write(b)
		x.data += n
		if err != nil {
			return err
		}
	}
	return nil
}

// Begin writes what the file is.
func (x *DataFileWriter) Begin(kind string, version int, at time.Time) error {
	head, _ := json.Marshal(view.DataFileHead{Kind: kind, Version: version, ExportedAt: at}) // it cannot fail
	err := x.put(head[:len(head)-1], []byte(`,"data":{`))
	x.data = 1 // the brace
	return err
}

// name goes on to the next name of the data, which is new, and begin of its
// value.
func (x *DataFileWriter) name(name string, begin ...byte) error {
	if x.names[name] {
		return fmt.Errorf("%w: %q was written already", ErrExportOrder, name)
	}
	if x.list != "" {
		if err := x.put([]byte("]")); err != nil {
			return err
		}
	}
	x.list = ""
	key, _ := json.Marshal(name) // a string cannot fail
	if len(x.names) > 0 {
		key = append([]byte(","), key...)
	}
	x.names[name] = true
	return x.put(key, []byte(":"), begin)
}

// Add writes records to the end of list, which it begins when it is new.
func (x *DataFileWriter) Add(list string, records ...any) error {
	if x.list != list || list == "" {
		if err := x.name(list, '['); err != nil {
			return err
		}
		x.list = list
		x.records[list] = 0
	}
	for _, r := range records {
		b, err := json.Marshal(r)
		if err != nil {
			return err
		}
		if x.records[list] > 0 {
			b = append([]byte(","), b...)
		}
		x.records[list]++
		if err := x.put(b); err != nil {
			return err
		}
	}
	return nil
}

// Set writes one value.
func (x *DataFileWriter) Set(name string, value any) error {
	b, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := x.name(name); err != nil {
		return err
	}
	return x.put(b)
}

// End ends the file.
func (x *DataFileWriter) End() (entity.DataFileSize, error) {
	end := "}"
	if x.list != "" {
		end = "]}"
	}
	if err := x.put([]byte(end)); err != nil {
		return entity.DataFileSize{}, err
	}
	data := x.data
	if err := errors.Join(x.put([]byte("}")), x.gz.Close()); err != nil {
		return entity.DataFileSize{}, err
	}
	return entity.DataFileSize{SHA256: hex.EncodeToString(x.sum.Sum(nil)), Size: x.sent.n, Data: data, Records: x.records}, nil
}

// FromDataFileToEntity reads file, one a DataFileWriter wrote. What it is comes
// first; of an account's file, which may be of a server that did not say, and of
// any that begins with a version, nothing more is read. It is nil when the file
// is not JSON of that shape.
func FromDataFileToEntity(file io.Reader) *entity.DataFile {
	in := &rawJSON{r: bufio.NewReader(file)}
	out := &entity.DataFile{}
	err := in.object(func(key string) error {
		switch key {
		case "kind":
			if err := in.small(&out.Kind); err != nil || out.Kind != addon.AccountFileKind {
				return err
			}
			return errOtherKind
		case "version":
			if out.Kind == "" {
				out.Kind = addon.AccountFileKind
				return errOtherKind
			}
			return in.small(&out.Version)
		case "exportedAt":
			return in.small(&out.ExportedAt)
		case "data":
			data, fits, err := in.value(entity.AccountImportMaxSectionBytes)
			switch {
			case err != nil:
				return err
			case !fits:
				out.TooLarge = true
			case !json.Valid(data):
				return errImportShape
			default:
				out.Data = data
			}
			return nil
		}
		_, _, err := in.value(0)
		return err
	})
	if errors.Is(err, errOtherKind) {
		return out
	}
	if err != nil || out.Kind == "" {
		return nil
	}
	if _, err := in.next(); !errors.Is(err, io.EOF) {
		return nil
	}
	return out
}

func fromDataNotesToViews(notes []addon.DataNote) []view.DataNote {
	out := make([]view.DataNote, len(notes))
	for i, n := range notes {
		out[i] = view.DataNote(n)
	}
	return out
}

// FromDataNotesToHeader is notes as a JSON list for a header, in plain ASCII.
func FromDataNotesToHeader(notes []addon.DataNote) []byte {
	b, _ := json.Marshal(fromDataNotesToViews(notes)) // strings cannot fail
	out := make([]byte, 0, len(b))
	for _, r := range string(b) {
		if r < 0x80 {
			out = append(out, byte(r))
			continue
		}
		for _, u := range utf16.Encode([]rune{r}) {
			out = fmt.Appendf(out, `\u%04x`, u)
		}
	}
	return out
}
