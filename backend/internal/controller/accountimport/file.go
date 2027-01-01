// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package accountimport

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	zlog "github.com/rs/zerolog/log"

	"github.com/agentrq/agentrq/backend/audit"
	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	mapper "github.com/agentrq/agentrq/backend/internal/mapper/model"
	"github.com/agentrq/agentrq/backend/internal/repository/base"
	"github.com/agentrq/agentrq/backend/internal/service/storage"
)

// storeWithin is how long after its upload began a file with no job is
// deleted: far longer than storing it takes, and than two servers' clocks
// differ.
const storeWithin = time.Hour

const msgNotStored = "The server could not store your file, so nothing was imported; try again in a few minutes"

// StoreWithin is how long the largest upload may take to or from a bucket: at
// 2 Mbit/s it does.
func StoreWithin() time.Duration {
	return 30*time.Second + time.Duration(entity.AccountImportMaxMB)*4*time.Second
}

// store puts gz, which it changes, in the store. A bucket may be readable by
// anybody who knows a key, so the key cannot be guessed, and the file is sealed
// with a secret only the job's row has.
func (c *controller) store(ctx context.Context, gz []byte) (entity.AccountImportStored, error) {
	random := make([]byte, 64)
	_, _ = rand.Read(random) // it never fails
	f := entity.AccountImportStored{Key: hex.EncodeToString(random[:32]), Secret: random[32:], Size: int64(len(gz)), Sum: sum(gz)}
	if err := c.Repository.ExpectImportFile(ctx, f.Key, time.Now().UTC().Add(storeWithin)); err != nil {
		return f, err
	}
	aead := sealing(f.Secret)
	if err := storage.SaveRaw(c.Store, f.Key, aead.Seal(gz[:0], make([]byte, aead.NonceSize()), gz, nil), ""); err != nil {
		zlog.Error().Err(storage.Keyless(err, f.Key)).Msg("[accountimport] failed to store an import's file")
		c.remove(ctx, f.Key)
		return f, &entity.AccountImportError{Status: http.StatusConflict, Message: msgNotStored}
	}
	return f, nil
}

// sealing seals one file with secret, which is of that file alone: so may its
// nonce be zero.
func sealing(secret []byte) cipher.AEAD {
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil
	}
	aead, _ := cipher.NewGCM(block) // AES has the size it wants
	return aead
}

// fetch reads a stored file as it came.
func (c *controller) fetch(f entity.AccountImportStored) ([]byte, error) {
	sealed, err := c.Store.LoadRaw(f.Key)
	if err != nil {
		return nil, storage.Keyless(err, f.Key)
	}
	aead := sealing(f.Secret)
	if aead == nil {
		return nil, errNotTheFile
	}
	gz, err := aead.Open(sealed[:0], make([]byte, aead.NonceSize()), sealed, nil)
	if err != nil || sum(gz) != f.Sum {
		return nil, errNotTheFile
	}
	return gz, nil
}

// drop deletes j's file, which no job names any more. One that cannot be deleted
// now is by the daily clean-up.
func (c *controller) drop(ctx context.Context, j entity.AccountImportJob) {
	if j.File.Key != "" && c.remove(ctx, j.File.Key) {
		fileLine(ctx, audit.AccountImportFileDelete, j).Msg("an import's file deleted")
	}
}

func (c *controller) remove(ctx context.Context, key string) bool {
	err := storage.Remove(c.Store, key)
	// However long that took.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	if err == nil {
		err = c.Repository.ForgetDeletedFile(ctx, mapper.FromImportFileKeyToDeletedFileModel(key))
	}
	if err != nil {
		zlog.Warn().Err(storage.Keyless(err, key)).Msg("[accountimport] an import's file is deleted later")
	}
	return err == nil
}

// queueStored is queue of j with its file, gz, which is deleted again unless a
// job has it.
func (c *controller) queueStored(ctx context.Context, j entity.AccountImportJob, gz []byte) (err error) {
	if j.File, err = c.store(ctx, gz); err != nil {
		return err
	}
	fileLine(ctx, audit.AccountImportFileStore, j).Msg("an import's file stored")
	err = c.queue(ctx, j)
	// A commit that failed may yet count.
	if err != nil && !errors.Is(err, base.ErrCommit) {
		c.drop(ctx, j)
		return err
	}
	approvedLine(ctx, j)
	return err
}
