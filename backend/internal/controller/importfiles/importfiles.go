// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

// Package importfiles fetches the files of an import once it is done, from the
// server they were on, and adds each to its task, message or Pano doc. The
// files wait in a table that every instance of the server works.
//
// A file's link is as good as a key to it, so it is in no log line here, nor in
// an error.
package importfiles

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/linkedfile"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const (
	// workers is how many files an instance fetches at once: each is held in
	// memory.
	workers = 2
	// claimTime is how long a claim lasts. A fetch has fetchTime, so it is over
	// before another instance may take its file.
	claimTime = 10 * time.Minute
	fetchTime = 8 * time.Minute
	// writeTime bounds the writes that end a claim, made even when the worker
	// is stopping.
	writeTime = 30 * time.Second
	// day is what account.importFilesMaxMb counts over.
	day = 24 * time.Hour
	// failedKept is how long a file that was given up is remembered.
	failedKept = 30 * day
)

// Why a file is given up, beside linkedfile's reasons. The database keeps these
// words, which never change.
const (
	// reasonGone is a file whose task, message or doc is gone.
	reasonGone linkedfile.Reason = "gone"
	// reasonHere is one whose doc has a file of its name, or no room.
	reasonHere linkedfile.Reason = "not_taken"
	// reasonDayLimit is one past account.importFilesMaxMb.
	reasonDayLimit linkedfile.Reason = "day_limit"
	// reasonOtherSize is one of another size than its entry says.
	reasonOtherSize linkedfile.Reason = "other_size"
	// reasonStopped is one the person stopped.
	reasonStopped linkedfile.Reason = "stopped"
)

var (
	// tick is how often a worker looks for a file that is due.
	tick = 5 * time.Second
	// forgetEvery is how often files given up long ago are forgotten.
	forgetEvery = time.Hour
	// againAfter is how long a file waits for each next try: five in all,
	// within a day.
	againAfter = []time.Duration{time.Minute, 10 * time.Minute, time.Hour, 6 * time.Hour}
)

// Params are what New takes.
type Params struct {
	Repository base.Repository
	// Adder stores a file and adds it to what it is of.
	Adder interface {
		AddImportedFile(ctx context.Context, f entity.AccountImportFile, data []byte) error
	}
	// Getter downloads one.
	Getter interface {
		Get(ctx context.Context, hosts linkedfile.Hosts, link string, most int64) ([]byte, error)
	}
	// Closed says whether an account is closed, which gets no file.
	Closed func(userID int64) bool
	// Email tells a person, by their id, how the files of their import ended.
	Email func(ctx context.Context, personID int64, subject, body string) error
}

// Fetcher fetches the files.
type Fetcher struct{ Params }

// New returns a Fetcher.
func New(p Params) *Fetcher { return &Fetcher{p} }

// Run fetches files until ctx ends.
func (c *Fetcher) Run(ctx context.Context) {
	var working sync.WaitGroup
	for range workers {
		working.Go(func() {
			defer recovery.Log("import files: working")
			every(ctx, tick, func() {
				for c.next(ctx) {
				}
			})
		})
	}
	every(ctx, forgetEvery, func() { c.forget(ctx) })
	working.Wait()
}

// every does do now and each period, until ctx ends.
func every(ctx context.Context, period time.Duration, do func()) {
	t := time.NewTicker(period)
	defer t.Stop()
	for {
		do()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (c *Fetcher) forget(ctx context.Context) {
	defer recovery.Log("import files: forgetting old ones")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return
	}
	defer end()
	if err := c.Repository.ForgetFailedImportFiles(ctx, time.Now().UTC().Add(-failedKept)); err != nil && ctx.Err() == nil {
		zlog.Error().Err(err).Msg("[importfiles] failed to forget old files")
	}
	// A server that stopped after a last file came never said so.
	jobs, err := c.Repository.ImportsWithFilesOver(ctx)
	if err != nil && ctx.Err() == nil {
		zlog.Error().Err(err).Msg("[importfiles] failed to look for files that ended")
	}
	for _, id := range jobs {
		c.ended(ctx, id)
	}
}

// next fetches a file that is due, false when there is none now.
func (c *Fetcher) next(ctx context.Context) bool {
	defer recovery.Log("import files: fetching one")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return false
	}
	defer end()
	now := time.Now().UTC()
	m, ok, err := c.Repository.ClaimAccountImportFile(ctx, now, now.Add(claimTime))
	if err != nil {
		if ctx.Err() == nil {
			zlog.Error().Err(err).Msg("[importfiles] failed to claim a file")
		}
		return false
	}
	if !ok {
		return false
	}
	f := mapper.FromAccountImportFileModelToEntity(m)
	fetching, cancel := context.WithTimeout(ctx, fetchTime)
	defer cancel()
	c.end(ctx, f, c.fetch(fetching, f))
	return true
}

// final gives a file up for r.
func final(r linkedfile.Reason) error { return &linkedfile.Error{Reason: r, Final: true} }

// fetch brings f in.
func (c *Fetcher) fetch(ctx context.Context, f entity.AccountImportFile) error {
	most := int64(entity.AttachmentMaxBytes()) // a Pano doc's too
	switch {
	case f.Attempts > len(againAfter)+1:
		// Its last try ended its server.
		return final(linkedfile.Failed)
	case c.Closed != nil && c.Closed(f.UserID):
		return final(reasonGone)
	case f.Size > most:
		return final(linkedfile.TooLarge)
	}
	// Two at once may both find room: the limit is passed by a file or so.
	had, err := c.Repository.AccountImportFilesSize(ctx, f.UserID, time.Now().UTC().Add(-day))
	if err != nil {
		return err
	}
	room := int64(entity.AccountImportFilesMaxMB)<<20 - had
	if room <= 0 || f.Size > room {
		return final(reasonDayLimit)
	}
	data, err := c.Getter.Get(ctx, entity.AccountImportFileHosts, f.Link, most)
	switch {
	case err != nil:
		return err
	case f.Size != 0 && int64(len(data)) != f.Size:
		// A page that says to sign in, or half a file.
		return &linkedfile.Error{Reason: reasonOtherSize}
	case int64(len(data)) > room:
		return final(reasonDayLimit)
	}
	return c.Adder.AddImportedFile(ctx, f, data)
}

// end writes how the claim of f ended: in, given up, or to be tried again.
func (c *Fetcher) end(ctx context.Context, f entity.AccountImportFile, err error) {
	stopped := ctx.Err() != nil
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTime)
	defer cancel()
	var why *linkedfile.Error
	switch {
	case err == nil:
		c.ended(ctx, f.JobID)
		return
	case errors.Is(err, base.ErrImportFileTaken):
		// Whoever has it ends it.
		return
	case errors.As(err, &why):
	case errors.Is(err, base.ErrNotFound):
		why = &linkedfile.Error{Reason: reasonGone, Final: true}
	case errors.Is(err, base.ErrImportFileHere):
		why = &linkedfile.Error{Reason: reasonHere, Final: true}
	default:
		// The server's own fault.
		why = &linkedfile.Error{Reason: linkedfile.Failed}
	}
	row, now := mapper.FromAccountImportFileEntityToModel(f), time.Now().UTC()
	line := zlog.Warn().Err(err).Int64("fileID", f.ID).Str("host", f.Host).Int("attempt", f.Attempts)
	if !why.Final && (stopped || f.Attempts <= len(againAfter)) {
		// Cut short by a stop, it is none of its tries.
		spent, due := f.Attempts-1, now
		if !stopped {
			due = due.Add(againAfter[spent])
			spent++
			line.Msg("[importfiles] a file did not come; it is tried again")
		}
		waits, err := c.Repository.PostponeAccountImportFile(ctx, row, spent, due)
		if err == nil && why.NoAnswer && !stopped {
			err = c.Repository.HostGaveNoAnswer(ctx, row, spent, due, "", now)
		}
		if err != nil {
			// Its claim ends by itself.
			zlog.Error().Err(err).Int64("fileID", f.ID).Msg("[importfiles] failed to postpone a file")
		} else if !waits {
			// It is in: only the answer to that was lost.
			c.ended(ctx, f.JobID)
		}
		return
	}
	line.Msg("[importfiles] a file is given up")
	gaveUp, err := c.Repository.FailAccountImportFile(ctx, row, string(why.Reason), now)
	if err == nil && why.NoAnswer {
		err = c.Repository.HostGaveNoAnswer(ctx, row, 0, now, string(why.Reason), now)
	}
	if err != nil {
		zlog.Error().Err(err).Int64("fileID", f.ID).Msg("[importfiles] failed to give a file up")
		return
	}
	if gaveUp {
		c.ended(ctx, f.JobID)
	}
}

// ended writes the audit line of a job's files after the last of them.
func (c *Fetcher) ended(ctx context.Context, jobID int64) {
	j, last, err := c.Repository.EndAccountImportFiles(ctx, jobID, time.Now().UTC())
	if err == nil && !last {
		return
	}
	if err != nil {
		zlog.Error().Err(err).Int64("jobID", jobID).Msg("[importfiles] failed to end the files of an import")
		return
	}
	counts, err := c.Repository.CountAccountImportFiles(ctx, jobID)
	now, failed := mapper.FromAccountImportFileCountModelsToEntity(counts), 0
	if err == nil {
		err = c.name(ctx, j.UserID, jobID, true, now.Failed)
	}
	if err != nil {
		zlog.Error().Err(err).Int64("jobID", jobID).Msg("[importfiles] failed to read how the files of an import ended")
		return
	}
	for _, n := range now.Failed {
		failed += n.Files
	}
	ctx = audit.ContextWithClient(ctx, audit.Client{
		Actor: audit.ActorSystem, RequestSource: audit.RequestSourceInternal,
		UserID: monoflake.ID(j.ByUserID).String(), AccountID: monoflake.ID(j.UserID).String(),
	})
	audit.SuccessFromContext(ctx, audit.AccountImportFileAdd).Str("job_id", monoflake.ID(jobID).String()).
		Int("files", now.In).Int("failed", failed).Msg("an import's files ended")
	if err := c.Email(ctx, j.ByUserID, endedSubject, endedBody(now)); err != nil {
		zlog.Error().Err(err).Int64("jobID", jobID).Msg("[importfiles] failed to email how the files of an import ended")
	}
}
