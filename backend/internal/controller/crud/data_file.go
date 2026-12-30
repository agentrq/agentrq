// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package crud

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
)

// DataFileController exports and imports the add-ons' own kinds of files, each
// an addon.DataFile. A kind no add-on has is entity.ErrNotFound.
type DataFileController interface {
	ExportDataFile(ctx context.Context, req entity.DataFileRequest, out entity.DataFileOut) (*entity.DataFileExported, error)
	// MayImportDataFile is nil when the person may import one, and else why not.
	MayImportDataFile(ctx context.Context, req entity.DataFileRequest) error
	CheckDataFile(ctx context.Context, req entity.DataFileImportRequest) (entity.AccountImported, error)
	ImportDataFile(ctx context.Context, req entity.DataFileImportRequest) (entity.AccountImported, error)
	DataFileNames(kind string) (entity.DataFileNames, bool)
	// DataFileImported tells the add-on how the import of req ended: with n, or
	// with failed.
	DataFileImported(ctx context.Context, req entity.DataFileImportRequest, n entity.AccountImported, failed error)
}

// notApprovedFile is why an import that would do other than what was approved
// is refused.
const notApprovedFile = "what it brings in here has changed since you approved it; import it again, and read what it says"

// accountFileNames are those of an account's own file.
var accountFileNames = entity.DataFileNames{Name: "an account's export", Where: "in Settings, Profile, Your Data"}

func (c *controller) dataFile(kind string) (addon.DataFile, error) {
	i := slices.IndexFunc(c.addOns.DataFiles, func(d addon.DataFile) bool { return d.Kind == kind })
	if i < 0 {
		return addon.DataFile{}, entity.ErrNotFound
	}
	return c.addOns.DataFiles[i], nil
}

func (c *controller) DataFileNames(kind string) (entity.DataFileNames, bool) {
	if kind == addon.AccountFileKind {
		return accountFileNames, true
	}
	d, err := c.dataFile(kind)
	return entity.DataFileNames{Name: d.Name, Where: d.Where, PerDay: d.PerDay}, err == nil
}

// otherKind says what a file of kind is, brought where another is imported.
func (c *controller) otherKind(kind string) string {
	names, known := c.DataFileNames(kind)
	if !known {
		return fmt.Sprintf("it is a file of the kind %.32q, which this server does not read", kind)
	}
	return fmt.Sprintf("it is %s; import it %s", names.Name, names.Where)
}

func dataFileQuery(req entity.DataFileRequest) addon.DataFileQuery {
	return addon.DataFileQuery{AccountID: req.UserID, PersonID: req.PersonID, Of: req.Of}
}

func (c *controller) MayImportDataFile(ctx context.Context, req entity.DataFileRequest) error {
	d, err := c.dataFile(req.Kind)
	if err != nil {
		return err
	}
	return guarded(func() error { return d.MayImport(ctx, dataFileQuery(req)) })
}

// ExportDataFile writes the file of req to out. It is asked, counted and given
// its turn as ExportAccountData is, and the add-on is told how it ended once it
// began.
func (c *controller) ExportDataFile(ctx context.Context, req entity.DataFileRequest, out entity.DataFileOut) (_ *entity.DataFileExported, failed error) {
	d, err := c.dataFile(req.Kind)
	if err != nil {
		return nil, err
	}
	q := dataFileQuery(req)
	if err := guarded(func() error { return d.MayExport(ctx, q) }); err != nil {
		return nil, err
	}
	of := base.FileOf{UserID: req.UserID, Kind: req.Kind, ThingID: req.Of}
	counted, err := c.countExport(ctx, of, d.PerDay, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	defer func() { failed = c.uncounted(ctx, counted, failed) }()
	leave, ok := c.bigWork.Take(ctx, exportWait)
	if !ok {
		return nil, entity.ErrAccountExportBusy
	}
	defer leave()
	defer bigwork.Lighter()()
	now := time.Now().UTC()
	size, notes, err := writeDataFile(ctx, d, q, out, now)
	if d.Exported != nil {
		// Who left has it told too.
		_ = guarded(func() error {
			d.Exported(context.WithoutCancel(ctx), q, addon.DataFileExported{SHA256: size.SHA256, Size: int64(size.Size), Records: size.Records, Err: err})
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	auditedFor(ctx, audit.AccountDataFileExport, req.UserID).Str("kind", req.Kind).Str("of", monoflake.ID(req.Of).String()).Str("sha256", size.SHA256).Msg("data file exported")
	return &entity.DataFileExported{ExportedAt: now, Notes: append(notes, tooLargeToImport(size)...)}, nil
}

// writeDataFile has the add-on write its data into out. A size is that of a
// whole file, or empty.
func writeDataFile(ctx context.Context, d addon.DataFile, q addon.DataFileQuery, out entity.DataFileOut, now time.Time) (size entity.DataFileSize, notes []addon.DataNote, err error) {
	if err := out.Begin(d.Kind, d.Version, now); err != nil {
		return size, nil, err
	}
	if err := guarded(func() (err error) {
		notes, err = d.Export(ctx, q, out)
		return err
	}); err != nil {
		return size, nil, fmt.Errorf("export the %s file: %w", d.Kind, err)
	}
	size, err = out.End()
	return size, notes, err
}

// tooLargeToImport says that an import would not take a file.
func tooLargeToImport(size entity.DataFileSize) []addon.DataNote {
	for _, l := range []struct {
		n, most int
		is      string
	}{
		{size.Size, entity.AccountImportMaxUpload, "is larger than"},
		{size.Data, entity.AccountImportMaxSectionBytes, "unpacks to more than"},
	} {
		if l.n > l.most {
			return []addon.DataNote{{Text: fmt.Sprintf("This file cannot be imported: it %s %d MB, the most an import takes", l.is, l.most>>20)}}
		}
	}
	return nil
}

// CheckDataFile holds a file to the server's rules and then to the add-on's,
// and writes nothing: what it would bring in, or an
// *entity.AccountImportRefused.
func (c *controller) CheckDataFile(ctx context.Context, req entity.DataFileImportRequest) (entity.AccountImported, error) {
	d, in, err := c.dataFileImport(req)
	if err != nil {
		return entity.AccountImported{}, err
	}
	var n entity.AccountImported
	err = c.repository.CheckDataFile(ctx, req.UserID, func(tx base.Tx) (err error) {
		n, err = askDataFile(tx, d.Check, in)
		return err
	})
	return n, importRefusal(err)
}

// ImportDataFile brings a file in, in one transaction: checked again inside it,
// refused when what that finds is not what the person approved, and written,
// with what it brought in kept on its job. A job that has that already wrote it
// before its server ended: it is its answer.
func (c *controller) ImportDataFile(ctx context.Context, req entity.DataFileImportRequest) (_ entity.AccountImported, failed error) {
	var n entity.AccountImported
	d, in, refused := c.dataFileImport(req)
	if refused == nil {
		// It was approved a while ago. Before the transaction, as the add-on asks
		// on a connection of its own.
		if err := c.MayImportDataFile(ctx, req.DataFileRequest); err != nil {
			refused = notAllowedNow(err)
		}
	}
	wrote := false
	if refused == nil && d.Store != nil {
		defer func() {
			// A failed commit may still count, and its files are then in use.
			if !wrote && !errors.Is(failed, base.ErrCommit) {
				dropStored(ctx, d, in)
			}
		}()
		// One that fails does not end it here: an attempt before may have
		// written it all.
		refused = guarded(func() (err error) {
			in.Stored, err = d.Store(ctx, in)
			return err
		})
	}
	kept, err := c.repository.ImportDataFile(ctx, base.DataFileRun{
		UserID: req.UserID, JobID: req.JobID, Attempts: req.Attempts,
		Write: func(tx base.Tx) (string, error) {
			if refused != nil {
				return "", refused
			}
			now, err := askDataFile(tx, d.Check, in)
			if err != nil {
				return "", err
			}
			if now.Approval != req.Approved {
				return "", &entity.AccountImportRefused{Problems: []string{notApprovedFile}, Reason: addon.DataFileChanged}
			}
			if n, err = askDataFile(tx, d.Write, in); err != nil {
				return "", err
			}
			return mapper.FromAccountImportResultEntityToJSON(entity.AccountImportResult{Imported: n}), nil
		},
	})
	if err != nil {
		return entity.AccountImported{}, importRefusal(err)
	}
	if kept != "" {
		return mapper.FromJSONToAccountImportResultEntity(kept).Imported, nil
	}
	wrote = true
	auditedFor(ctx, audit.AccountDataFileImport, req.UserID).Str("kind", req.Kind).Str("of", monoflake.ID(req.Of).String()).
		Str("job_id", monoflake.ID(req.JobID).String()).Str("sha256", req.SHA256).
		Int("unchanged", n.Unchanged).Int("skipped", len(n.Skipped)).Msg("data file imported")
	return n, nil
}

// dropStored has the add-on delete what it stored of in. A stopping server waits
// for it only so long.
func dropStored(ctx context.Context, d addon.DataFile, in addon.DataFileImport) {
	stopping := ctx.Err() != nil
	ctx = context.WithoutCancel(ctx)
	if stopping {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, dropWhenStopping)
		defer cancel()
	}
	if err := guarded(func() error {
		d.Drop(ctx, in.DataFileQuery, in.Stored)
		return nil
	}); err != nil {
		zlog.Error().Err(err).Str("kind", d.Kind).Msg("[crud] an add-on failed to delete what an import stored")
	}
}

// notAllowedNow is MayImportDataFile's err for who approved the import and may
// no longer make it. One that is no answer stays: the import is tried again.
func notAllowedNow(err error) error {
	var refused *entity.AccountImportRefused
	switch err = importRefusal(err); {
	case errors.Is(err, entity.ErrNotFound) || errors.Is(err, addon.ErrNotFound):
		refused = &entity.AccountImportRefused{Problems: []string{"what it was to be imported into is gone, or no longer yours to change"}}
	case !errors.As(err, &refused):
		return err
	}
	refused.Reason = addon.DataFileNotAllowed
	return refused
}

func (c *controller) DataFileImported(ctx context.Context, req entity.DataFileImportRequest, n entity.AccountImported, failed error) {
	d, err := c.dataFile(req.Kind)
	if err != nil || d.Imported == nil {
		return
	}
	r := addon.DataFileImported{JobID: req.JobID, SHA256: req.SHA256, Err: failed}
	var refused *entity.AccountImportRefused
	switch {
	case failed == nil:
		for _, a := range n.AddOns {
			r.Counts = append(r.Counts, addon.AccountDataCount{Label: a.Label, N: a.Count})
		}
	case errors.As(failed, &refused):
		r.Reason = cmp.Or(refused.Reason, addon.DataFileRefused)
	default:
		r.Reason = addon.DataFileFailed
	}
	if err := guarded(func() error {
		d.Imported(ctx, dataFileQuery(req.DataFileRequest), r)
		return nil
	}); err != nil {
		zlog.Error().Err(err).Str("kind", req.Kind).Msg("[crud] an add-on failed over how an import ended")
	}
}

// dataFileImport is req for its add-on, once the file is one of its kind.
func (c *controller) dataFileImport(req entity.DataFileImportRequest) (d addon.DataFile, in addon.DataFileImport, err error) {
	if d, err = c.dataFile(req.Kind); err != nil {
		return d, in, &entity.AccountImportRefused{Problems: []string{"this server no longer has what it is for"}}
	}
	f, why := req.File, ""
	switch now := time.Now().UTC(); {
	case f == nil:
		why = fmt.Sprintf("it is not %s from AgentRQ", d.Name)
	case f.Kind != d.Kind:
		why = c.otherKind(f.Kind)
	case f.Version < 1 || f.Version > d.Version:
		why = fmt.Sprintf("it is version %d, and this server reads up to version %d", f.Version, d.Version)
	case f.TooLarge:
		why = fmt.Sprintf("it holds more than %d MB, the most an import takes", entity.AccountImportMaxSectionBytes>>20)
	case f.ExportedAt.IsZero():
		why = "it has no export time"
	case f.ExportedAt.After(now.Add(accountImportClockSkew)):
		why = fmt.Sprintf("it says it was exported at %s, later than this server's clock", stamp(f.ExportedAt))
	case f.Data == nil:
		why = "it holds no data"
	default:
		return d, addon.DataFileImport{
			DataFileQuery: dataFileQuery(req.DataFileRequest), Version: f.Version, Data: f.Data,
			ExportedAt: f.ExportedAt.UTC(), SHA256: req.SHA256, JobID: req.JobID,
		}, nil
	}
	return d, in, &entity.AccountImportRefused{Problems: []string{why}}
}

// askDataFile runs step, the add-on's Check or Write, on in.
func askDataFile(tx base.Tx, step func(base.Tx, addon.DataFileImport) (addon.DataFileResult, error), in addon.DataFileImport) (entity.AccountImported, error) {
	var r addon.DataFileResult
	err := guarded(func() (err error) {
		r, err = step(tx, in)
		return err
	})
	if errors.Is(err, entity.ErrNotFound) || errors.Is(err, addon.ErrNotFound) {
		// What it missed is no account, nor a page, that is gone.
		err = fmt.Errorf("the data file: %v", err)
	}
	if err != nil {
		return entity.AccountImported{}, err
	}
	return dataFileResult(in.DataFileQuery, r)
}

// dataFileResult is r as an import answers it. It is refused when it names more
// than a person can be shown.
func dataFileResult(q addon.DataFileQuery, r addon.DataFileResult) (entity.AccountImported, error) {
	n := entity.AccountImported{Unchanged: r.Unchanged, Notes: r.Notes, Approval: dataFileApproval(q, r)}
	for _, c := range r.Counts {
		n.AddOns = append(n.AddOns, entity.AccountImportedCount{Label: c.Label, Count: c.N})
	}
	n.Skipped = r.Skipped
	if more := len(r.Skipped) - entity.AccountImportMaxProblems; more > 0 {
		n.Skipped = append(slices.Clone(r.Skipped[:entity.AccountImportMaxProblems]), fmt.Sprintf("and %d more left out", more))
	}
	shown := 0
	for _, l := range r.Shown {
		n.Shown = append(n.Shown, entity.AccountImportedList{Label: l.Label, Items: l.Items})
		for _, item := range l.Items {
			shown += entity.ShownSize(item)
		}
	}
	for _, t := range r.Texts {
		n.AgentTexts = append(n.AgentTexts, entity.AccountImportText{Kind: entity.AccountImportTextKind(t.Label), Title: t.Title, Text: t.Text})
		shown += entity.ShownSize(t.Title)
	}
	if shown > entity.AccountImportMaxShownText {
		return entity.AccountImported{}, &entity.AccountImportRefused{Problems: []string{fmt.Sprintf("it names more than you can be shown: more than %d MB", entity.AccountImportMaxShownText>>20)}}
	}
	return n, nil
}

// dataFileApproval stands for all of r, brought into q's thing. Its texts are in it one by one, as
// together they may be all of the file.
func dataFileApproval(q addon.DataFileQuery, r addon.DataFileResult) string {
	h := sha256.New()
	enc := json.NewEncoder(h) // strings and numbers into a hash: it cannot fail
	texts := r.Texts
	r.Texts = nil
	_, _ = enc.Encode(q), enc.Encode(r)
	for _, t := range texts {
		_ = enc.Encode(t)
	}
	return hex.EncodeToString(h.Sum(nil))
}
