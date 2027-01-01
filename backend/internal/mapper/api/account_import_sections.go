// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package api

import (
	"bufio"
	"encoding/json"
	"io"
	"slices"
	"strings"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
)

const (
	// sectionPart is how much of a section is read into one piece.
	sectionPart = 1 << 20
	// smallValue bounds a key, and what is not a section's data.
	smallValue = 1 << 10
)

// sections reads the value of "sections" into out, past f's decoder, which
// has room for a whole value or none: a section over
// entity.AccountImportMaxSectionBytes is read to nowhere and marked, and the
// rest of the file is read as ever.
func (f *importFile) sections(out map[string]entity.AccountExportSection) error {
	in := &rawJSON{r: bufio.NewReader(io.MultiReader(f.dec.Buffered(), f.bounded.r))}
	if err := in.after(':'); err != nil {
		return err
	}
	err := in.object(func(name string) error {
		var s entity.AccountExportSection
		if err := in.object(func(key string) error { return in.sectionField(key, &s) }); err != nil {
			return err
		}
		out[name] = s
		return counted(&f.records, entity.AccountImportMaxRecords)
	})
	if err != nil {
		return err
	}
	// What follows is the rest of the file's object: a new decoder is put
	// inside one.
	f.read(io.MultiReader(strings.NewReader(`{"":null`), in.r))
	for range 3 {
		_, _ = f.dec.Token() // the three just written
	}
	return nil
}

// rawJSON reads JSON as it is written, a byte at a time.
type rawJSON struct {
	r *bufio.Reader
}

// sectionField reads the value of a section's key into s.
func (j *rawJSON) sectionField(key string, s *entity.AccountExportSection) error {
	switch key {
	case "version":
		return j.small(&s.Version)
	case "data":
		data, fits, err := j.value(entity.AccountImportMaxSectionBytes)
		switch {
		case err != nil:
			return err
		case !fits:
			s.TooLarge = true
		case !json.Valid(data):
			return errImportShape
		default:
			s.Data = data
		}
		return nil
	}
	_, _, err := j.value(0)
	return err
}

// next is the next byte that is no white space.
func (j *rawJSON) next() (byte, error) {
	for {
		b, err := j.r.ReadByte()
		if err != nil || !isJSONSpace(b) {
			return b, err
		}
	}
}

func isJSONSpace(b byte) bool { return b == ' ' || b == '\n' || b == '\r' || b == '\t' }

// after reads past want, which is next.
func (j *rawJSON) after(want byte) error {
	b, err := j.next()
	if err == nil && b != want {
		err = errImportShape
	}
	return err
}

// small reads the next value, a short one, into v.
func (j *rawJSON) small(v any) error {
	raw, fits, err := j.value(smallValue)
	if err != nil {
		return err
	}
	if !fits || json.Unmarshal(raw, v) != nil {
		return errImportShape
	}
	return nil
}

// object reads the next value, an object or null, with field for each of its
// keys, which reads that key's value.
func (j *rawJSON) object(field func(key string) error) error {
	b, err := j.next()
	if err != nil {
		return err
	}
	if b != '{' {
		_ = j.r.UnreadByte() // one was just read
		// Into a pointer to no fields, what is neither an object nor null fails.
		var none *struct{}
		return j.small(&none)
	}
	if b, err = j.next(); err != nil || b == '}' {
		return err
	}
	_ = j.r.UnreadByte()
	for {
		var key string
		if err := j.small(&key); err != nil {
			return err
		}
		if err := j.after(':'); err != nil {
			return err
		}
		if err := field(key); err != nil {
			return err
		}
		switch b, err := j.next(); {
		case err != nil:
			return err
		case b == '}':
			return nil
		case b != ',':
			return errImportShape
		}
	}
}

// value reads the next value, whatever it is, and answers its bytes when they
// are most at most; a longer one is read to nowhere. It finds where the value
// ends, and leaves whether it is JSON to its reader.
func (j *rawJSON) value(most int) (raw []byte, fits bool, err error) {
	b, err := j.next()
	if err != nil {
		return nil, false, err
	}
	var parts [][]byte
	var part []byte
	size, depth := 0, 0
	inString, escaped := false, false
	for {
		if size++; size <= most {
			if len(part) == sectionPart {
				parts, part = append(parts, part), make([]byte, 0, sectionPart)
			}
			part = append(part, b)
		} else {
			parts, part = nil, nil
		}
		ends := false
		switch {
		case escaped:
			escaped = false
		case inString:
			escaped = b == '\\'
			inString = b != '"'
			ends = !inString && depth == 0
		case b == '"':
			inString = true
		case b == '{' || b == '[':
			depth++
		case b == '}' || b == ']':
			depth--
			ends = depth == 0
		}
		if depth < 0 {
			return nil, false, errImportShape
		}
		if !ends && !inString && depth == 0 {
			// A number or a word: what follows it ends it.
			after, err := j.r.Peek(1)
			ends = err != nil || isJSONSpace(after[0]) || strings.IndexByte(",:]}", after[0]) >= 0
		}
		if ends {
			return slices.Concat(append(parts, part)...), size <= most, nil
		}
		if b, err = j.r.ReadByte(); err != nil {
			return nil, false, err
		}
	}
}
