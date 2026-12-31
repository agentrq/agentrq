// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/mustafaturan/monoflake"
	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/addon"
	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/data/writepass"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/bigwork"
	"github.com/agentrq/agentrq/backend/internal/service/recovery"
)

const (
	// staleAfter is how long a running job may go without its instance's
	// heartbeat before another takes it: its instance died, and with it the
	// import's transaction, so nothing of it was written.
	staleAfter = 5 * time.Minute
	// maxAttempts is how many times a job is run before it fails for good.
	maxAttempts = 3
	// writeTimeout bounds the writes that end a run, made even when the
	// worker is stopping, so no job stays claimed by an instance that is up.
	writeTimeout = 30 * time.Second
	// maxReasonChars caps a reason an add-on gave.
	maxReasonChars = 500
)

// reasonClosed is why a job of an account closed meanwhile ends.
const reasonClosed = "the account was closed before the import began"

var (
	// tick is how often the worker looks for a job no kick told it of: one
	// queued on another instance, or left behind by one that died.
	tick = 5 * time.Second
	// heartbeat is how often a running job's instance says it is still at
	// it, well inside staleAfter.
	heartbeat = time.Minute
	// againAfter is how long a job waits for each next attempt: a store or a
	// database that is away may be back by then.
	againAfter = []time.Duration{time.Minute, 5 * time.Minute}
)

func (c *controller) Run(ctx context.Context) {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		c.workQueue(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.kick:
		}
	}
}

// workQueue runs the jobs there are, one at a time, until none is left, the
// worker stops, or one goes back in the queue: that one waits for the next
// tick.
func (c *controller) workQueue(ctx context.Context) {
	for c.next(ctx) {
	}
}

// next claims a job, once no check is under way here, and runs it. It is
// false when there is nothing more to do now.
func (c *controller) next(ctx context.Context) bool {
	defer recovery.Log("account import: running the queue")
	end, ok := writepass.Begin(ctx)
	if !ok {
		return false
	}
	defer end()
	leave, ok := c.Work.Take(ctx, 0)
	if !ok {
		return false
	}
	defer leave()
	now := time.Now().UTC()
	m, ok, err := c.Repository.ClaimAccountImportJob(ctx, now, now.Add(-staleAfter))
	if err != nil {
		if ctx.Err() == nil {
			zlog.Error().Err(err).Msg("[accountimport] failed to claim a job")
		}
		return false
	}
	if !ok {
		return false
	}
	defer bigwork.Lighter()()
	return c.run(ctx, mapper.FromAccountImportJobModelToEntity(m))
}

// run brings j in and ends it: done, failed, or back in the queue for another
// attempt, which it answers false for.
func (c *controller) run(ctx context.Context, j entity.AccountImportJob) bool {
	over := j.Attempts > maxAttempts
	ctx = entity.WithPerson(ctx, j.PersonID)
	ctx = audit.ContextWithClient(ctx, audit.Client{
		Actor: audit.ActorSystem, RequestSource: audit.RequestSourceInternal,
		UserID: monoflake.ID(j.PersonID).String(), AccountID: monoflake.ID(j.UserID).String(),
	})
	imported, err := c.bringIn(ctx, j, over)
	if over && err != nil && !errors.Is(err, base.ErrNoAccount) {
		err = errGivenUp
	}
	// What ends the run is written even when the worker is stopping.
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	var refused *entity.AccountImportRefused
	switch {
	case err == nil:
		j.Status, j.Imported = entity.AccountImportDone, imported
		c.end(wctx, j, entity.AccountImportOutcomeImported, &doneEmail, nil)
	case errors.As(err, &refused):
		j.Status, j.Reasons = entity.AccountImportFailed, shortened(refused.Problems)
		c.end(wctx, j, entity.AccountImportOutcomeRefused, &refusedEmail, err)
	case errors.Is(err, base.ErrNoAccount):
		// Nobody to tell.
		j.Status = entity.AccountImportFailed
		c.end(wctx, j, entity.AccountImportOutcomeFailed, nil, err)
	case j.Attempts < maxAttempts || ctx.Err() != nil:
		// Cut short by a stop, it is not the job's fault, nor one of its
		// attempts: another instance, or the next start, runs it again.
		spent, now := j.Attempts, time.Now().UTC()
		due := now.Add(againAfter[min(spent, len(againAfter))-1])
		if ctx.Err() != nil {
			spent, due = spent-1, now
		}
		zlog.Warn().Err(err).Int64("jobID", j.ID).Int("attempt", j.Attempts).Msg("[accountimport] an import failed; it is queued again")
		if _, err := c.Repository.RequeueAccountImportJob(wctx, j.ID, j.Attempts, spent, now, due); err != nil {
			zlog.Error().Err(err).Int64("jobID", j.ID).Msg("[accountimport] failed to queue an import again")
		}
		return false
	default:
		zlog.Error().Err(err).Int64("jobID", j.ID).Int("attempt", j.Attempts).Msg("[accountimport] an import failed for good")
		j.Status = entity.AccountImportFailed
		c.end(wctx, j, entity.AccountImportOutcomeFailed, &failedEmail, err)
	}
	return true
}

// bringIn unpacks j's file and imports it, keeping j claimed while it runs. Its
// id names the run: a retry of one that committed is told so. With over, each
// attempt ended its server, or it would have ended there: it is run without its
// file, as is one whose file cannot be read. Such a run writes nothing, and says
// if one before it committed.
func (c *controller) bringIn(ctx context.Context, j entity.AccountImportJob, over bool) (n entity.AccountImported, err error) {
	defer recovery.Into(&err, "account import: bringing a file in")
	// Asked again: it was queued a while ago.
	if c.Closed(j.UserID) {
		return n, &entity.AccountImportRefused{Problems: []string{reasonClosed}, Reason: addon.DataFileNotAllowed}
	}
	done := make(chan struct{})
	var beating sync.WaitGroup
	beats := context.WithoutCancel(ctx)
	beating.Go(func() {
		defer recovery.Log("account import: keeping a job claimed")
		c.beat(beats, j, done)
	})
	defer func() {
		close(done)
		beating.Wait()
	}()
	var gz []byte
	if !over {
		var unread error
		if gz, unread = c.fetch(j.File); unread != nil {
			defer func() {
				if err != nil && !errors.Is(err, base.ErrNoAccount) {
					err = unread
				}
			}()
		}
	}
	if j.Kind != addon.AccountFileKind {
		return c.Importer.ImportDataFile(ctx, entity.DataFileImportRequest{
			DataFileRequest: jobFile(j),
			File:            unpack(gz, c.ReadDataFile), SHA256: j.File.Sum, JobID: j.ID, Attempts: j.Attempts, Approved: j.Approved,
		})
	}
	return c.Importer.ImportAccountData(ctx, entity.AccountImportRequest{UserID: j.UserID, PersonID: j.PersonID, JobID: j.ID, File: unpack(gz, c.Read), Approved: j.Approved})
}

func jobFile(j entity.AccountImportJob) entity.DataFileRequest {
	return entity.DataFileRequest{Kind: j.Kind, Of: j.Of, UserID: j.UserID, PersonID: j.PersonID}
}

// beat keeps j claimed until done is closed.
func (c *controller) beat(ctx context.Context, j entity.AccountImportJob, done <-chan struct{}) {
	t := time.NewTicker(heartbeat)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if err := c.Repository.HeartbeatAccountImportJob(ctx, j.ID, j.Attempts, time.Now().UTC()); err != nil {
				zlog.Warn().Err(err).Int64("jobID", j.ID).Msg("[accountimport] failed to keep an import claimed")
			}
		}
	}
}

// end writes how j ended, for failed or nil, audits and counts it, tells the add-on whose
// file it is, sends mail about it, nil for none, and deletes the file.
// When another instance took j meanwhile, that one ends it itself.
func (c *controller) end(ctx context.Context, j entity.AccountImportJob, outcome string, mail *endEmail, failed error) {
	ok, err := c.Repository.FinishAccountImportJob(ctx, j.ID, j.Attempts, j.File.Key,
		mapper.FromAccountImportStatusEntityToModel(j.Status), mapper.FromAccountImportResultEntityToJSON(j.AccountImportResult), time.Now().UTC())
	if err != nil {
		if errors.Is(err, base.ErrCommit) {
			// It may have ended, and then nothing else says so. If not, the next
			// attempt's line follows this one.
			endedLine(ctx, j, failed)
		}
		zlog.Error().Err(err).Int64("jobID", j.ID).Msg("[accountimport] failed to end an import")
		return
	}
	if !ok {
		zlog.Warn().Int64("jobID", j.ID).Msg("[accountimport] another instance took an import meanwhile")
		return
	}
	// Last: a store that hangs keeps nobody from being told.
	defer c.drop(ctx, j)
	endedLine(ctx, j, failed)
	c.count(ctx, outcome, j.Kind, j.UserID)
	if j.Kind != addon.AccountFileKind {
		c.Importer.DataFileImported(ctx, entity.DataFileImportRequest{DataFileRequest: jobFile(j), SHA256: j.File.Sum, JobID: j.ID}, j.Imported, failed)
	}
	if mail == nil {
		return
	}
	names, _ := c.Importer.DataFileNames(j.Kind)
	if err := c.Email(ctx, j.PersonID, mail.subject, mail.render(j, names)); err != nil {
		zlog.Error().Err(err).Int64("jobID", j.ID).Msg("[accountimport] failed to email how an import ended")
	}
}

// shortened are the first entity.AccountImportMaxProblems of reasons and their
// last, which may count the rest, each cut to maxReasonChars.
func shortened(reasons []string) []string {
	out := make([]string, 0, min(len(reasons), entity.AccountImportMaxProblems+1))
	for _, r := range reasons[:min(len(reasons), entity.AccountImportMaxProblems+1)] {
		if chars := []rune(r); len(chars) > maxReasonChars {
			r = string(chars[:maxReasonChars])
		}
		out = append(out, r)
	}
	return out
}
