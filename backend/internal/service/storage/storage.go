// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package storage

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/agentrq/agentrq/backend/internal/service/s3"
	"github.com/mustafaturan/monoflake"
)

type Service interface {
	Save(id string, dataBase64 string) error
	Load(id string) (string, error)
	LoadRaw(id string) ([]byte, error)
	Delete(id string) error
}

func (s *fallbackService) Load(id string) (string, error) {
	if data, err := s.primary.Load(id); err == nil {
		return data, nil
	}
	return s.fallback.Load(id)
}

func (s *fallbackService) LoadRaw(id string) ([]byte, error) {
	data, err := s.primary.LoadRaw(id)
	if err == nil {
		return data, nil
	}
	old, oldErr := s.fallback.LoadRaw(id)
	switch {
	case oldErr == nil:
		return old, nil
	// The error worth hearing: a failed read over a "no such file".
	case NoFile(err) && !NoFile(oldErr):
		return nil, oldErr
	}
	return nil, err
}

func (s *fallbackService) Delete(id string) error {
	// Both, always: a bucket says a key it never held is deleted.
	err, old := s.primary.Delete(id), s.fallback.Delete(id)
	switch {
	case err != nil && !holdsNone(err):
		return err
	case old != nil && !holdsNone(old):
		return old
	case old == nil:
		return nil
	}
	return err
}

// AttachmentKey is where an attachment is kept, w-<workspace>/<task>/<id>,
// every id in base62. svc must accept nested keys (NewNested or S3).
func AttachmentKey(workspaceID, taskID int64, id string) string {
	return AttachmentPrefix(workspaceID) + monoflake.ID(taskID).String() + "/" + id
}

// AttachmentPrefix starts the key of every attachment kept under a workspace.
func AttachmentPrefix(workspaceID int64) string {
	return "w-" + monoflake.ID(workspaceID).String() + "/"
}

// AttachmentRoute is where the API serves an attachment of a task to its
// signed-in owner: its link when the store makes no public one.
func AttachmentRoute(workspaceID, taskID int64, id string) string {
	return "/api/v1/workspaces/" + monoflake.ID(workspaceID).String() + "/tasks/" + monoflake.ID(taskID).String() + "/attachments/" + id
}

// SaveAttachment saves an attachment of a task and returns its public URL, or
// "" when svc keeps blobs to be read through the server only.
func SaveAttachment(svc Service, workspaceID, taskID int64, id, dataBase64, contentType string) (string, error) {
	return SaveBlob(svc, AttachmentKey(workspaceID, taskID, id), dataBase64, contentType)
}

// SaveRawAttachment keeps a downloaded file without a base64 round trip.
// The outer store still determines the public link.
func SaveRawAttachment(svc Service, workspaceID, taskID int64, id string, data []byte, contentType string) (string, error) {
	key := AttachmentKey(workspaceID, taskID, id)
	if err := SaveRaw(svc, key, data, contentType); err != nil {
		return "", err
	}
	return PublicURL(svc, key), nil
}

// SaveRaw is Save of data as it is: base64 of a large file is a third more.
func SaveRaw(svc Service, key string, data []byte, contentType string) error {
	store := svc
	for {
		switch s := store.(type) {
		case *fallbackService:
			store = s.primary
		case *localPublic:
			store = s.Service
		case interface {
			saveRaw(string, []byte, string) error
		}:
			return s.saveRaw(key, data, contentType)
		default:
			_, err := SaveBlob(svc, key, base64.StdEncoding.EncodeToString(data), contentType)
			return err
		}
	}
}

// OwnsFlat reports whether the account may read or delete the file svc keeps
// flat under id. A store that cannot say whose it is lets nobody.
func OwnsFlat(svc Service, userID int64, id string) bool {
	s, ok := svc.(interface{ OwnsFlat(int64, string) bool })
	return ok && legacyID(id) && s.OwnsFlat(userID, id)
}

// AttachmentRef is an attachment as a task, or a message of it, names it.
type AttachmentRef struct {
	TaskID int64
	// ParentID is the task's parent: for a scheduled run, its schedule,
	// whose files the run names.
	ParentID int64
	ID       string
	Link     string
}

// attachmentLink finds the workspace and task parts of an attachment's link.
var attachmentLink = regexp.MustCompile(`/(w-[0-9A-Za-z]{11}/)([0-9A-Za-z]{11})/`)

// LinkedKey is the key a saved file link names for the attachment id, "" for
// a link that names none. It is another task's for a run, and another
// workspace's for a task moved since.
func LinkedKey(link, id string) string {
	if m := attachmentLink.FindStringSubmatch(link); m != nil {
		return m[1] + m[2] + "/" + id
	}
	return ""
}

// Owners are the tasks the file may be kept under: the one that saved it,
// which its link names. Without a link, as for a file kept flat, that is the
// task or, for a run, its schedule. Only a task under another, as a run is,
// names a file not its own: any other's link reaches no other task's file.
func (a AttachmentRef) Owners() []int64 {
	if a.ParentID == 0 {
		return []int64{a.TaskID}
	}
	if m := attachmentLink.FindStringSubmatch(a.Link); m != nil {
		return []int64{monoflake.IDFromBase62(m[2]).Int64()}
	}
	return []int64{a.TaskID, a.ParentID}
}

// Keys are the keys the file may be kept under: in the workspace the task is
// in, and in the one its link names, where it stayed if the task was moved
// since.
func (a AttachmentRef) Keys(workspaceID int64) []string {
	var named string
	if m := attachmentLink.FindStringSubmatch(a.Link); m != nil && m[1] != AttachmentPrefix(workspaceID) {
		named = m[1]
	}
	var keys []string
	for _, owner := range a.Owners() {
		keys = append(keys, AttachmentKey(workspaceID, owner, a.ID))
		if named != "" {
			keys = append(keys, named+monoflake.ID(owner).String()+"/"+a.ID)
		}
	}
	return keys
}

// DeleteAttachmentRef removes an attachment wherever it may be kept: under
// each of workspaceIDs, the workspace's own and former ones, where its link
// names, and, when flat, under its bare id, for which the caller has asked
// OwnsFlat. Each key is deleted once.
func DeleteAttachmentRef(svc Service, workspaceIDs []int64, a AttachmentRef, flat bool) {
	var keys []string
	for _, workspaceID := range workspaceIDs {
		keys = append(keys, a.Keys(workspaceID)...)
	}
	slices.Sort(keys)
	for _, key := range slices.Compact(keys) {
		_ = svc.Delete(key)
	}
	if flat {
		_ = svc.Delete(a.ID)
	}
}

// LoadAttachment reads an attachment of a task of the account userID. One
// saved before keys named the workspace and task is looked for under its
// bare id, when it is that account's.
func LoadAttachment(svc Service, userID, workspaceID int64, a AttachmentRef) ([]byte, error) {
	var failed error
	for _, key := range a.Keys(workspaceID) {
		data, err := svc.LoadRaw(key)
		if err == nil {
			return data, nil
		}
		// The error worth hearing: a failed read over a "no such file".
		if failed == nil || NoFile(failed) && !NoFile(err) {
			failed = err
		}
	}
	if OwnsFlat(svc, userID, a.ID) {
		return svc.LoadRaw(a.ID)
	}
	if s, ok := svc.(interface{ Merged(int64) []int64 }); ok && a.Link == "" && NoFile(failed) {
		for _, other := range s.Merged(workspaceID) {
			for _, key := range a.Keys(other) {
				if data, err := svc.LoadRaw(key); err == nil {
					return data, nil
				}
			}
		}
	}
	return nil, failed
}

// FlatFile is a file kept under its bare id, from before keys named the
// workspace and task, and when it was written.
type FlatFile struct {
	ID    string
	Saved time.Time
}

// FlatFiles lists those kept in dir.
func FlatFiles(dir string) ([]FlatFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	return flatFiles(entries)
}

func flatFiles(entries []os.DirEntry) ([]FlatFile, error) {
	var out []FlatFile
	for _, e := range entries {
		if !e.Type().IsRegular() || !legacyID(e.Name()) {
			continue
		}
		info, err := e.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue // deleted since the listing
		}
		if err != nil {
			return nil, err
		}
		out = append(out, FlatFile{ID: e.Name(), Saved: info.ModTime()})
	}
	return out, nil
}

// Storable reports whether a file can be kept under key: no store takes
// another, so nothing is ever there.
func Storable(key string) bool {
	return len(key) <= maxKey && utf8.ValidString(key) && !strings.ContainsRune(key, 0) && validKey(key) == nil
}

// ServerID reports whether the server could have given a file id. A file under
// AttachmentKey only ever had such an id.
func ServerID(id string) bool { return len(id) <= 64 && legacyID(id) }

// maxKey is the longest key S3 takes, in bytes.
const maxKey = 1024

// errMissingNotRefused is a store that says a file is missing, so refused the
// other one for another reason.
const errMissingNotRefused err = "a missing file is not refused: the refused one is there"

// errInvalidID refuses an id no file is kept under.
const errInvalidID err = "invalid storage id"

type err string

func (e err) Error() string { return string(e) }

// holdsNone reports whether a delete failed because the store has no such
// file: none is there, or none could be under that name.
func holdsNone(err error) bool {
	// ENOTDIR: a key under one that is a file.
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, errInvalidID) || errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, syscall.ENOTDIR)
}

// NoFile reports whether a load failed because no file is there to read,
// rather than for a failure worth trying again.
func NoFile(err error) bool {
	return holdsNone(err)
}

// Refused reports whether a load failed because the bucket will not answer,
// of a file it holds or, without s3:ListBucket, of one it does not.
func Refused(err error) bool {
	return errors.Is(err, s3.ErrAccessDenied)
}

// RefusalMeansMissing probes a bucket that refused a read, with key, which
// must hold none. It returns nil when the bucket refuses for that key too,
// so cannot say a file is missing, yet reads a file once written there.
func RefusalMeansMissing(svc Service, key string) error {
	// One that answers "no such file" here did not refuse for that.
	switch _, err := svc.LoadRaw(key); {
	case Refused(err):
	case err == nil || NoFile(err):
		return errMissingNotRefused
	default:
		return err
	}
	if err := svc.Save(key, probeData); err != nil {
		return err
	}
	_, err := svc.LoadRaw(key)
	_ = svc.Delete(key)
	return err
}

// probeData is what RefusalMeansMissing writes, in base64.
const probeData = "cHJvYmU="

// Remove deletes the file at key. One that is not there is removed already;
// any other failure is worth trying again.
func Remove(svc Service, key string) error {
	if err := svc.Delete(key); err != nil && !holdsNone(err) {
		return err
	}
	return nil
}

// AvatarPrefix starts the key of every sign-in picture kept for a user.
func AvatarPrefix(userID int64) string { return "u-" + monoflake.ID(userID).String() + "/" }

// avatarName is the last part of a kept picture's key: a hash of its content.
var avatarName = regexp.MustCompile(`^[0-9a-f]{16}\.png$`)

// AvatarKey is the key of the user's picture kept at link, or "" for a link
// that is not to one, such as the sign-in provider's own.
func AvatarKey(userID int64, link string) string {
	if name := path.Base(link); avatarName.MatchString(name) {
		return AvatarPrefix(userID) + name
	}
	return ""
}

// DeleteAttachment removes an attachment of a task of the account userID,
// wherever LoadAttachment would find it.
func DeleteAttachment(svc Service, userID, workspaceID, taskID int64, id string) {
	_ = svc.Delete(AttachmentKey(workspaceID, taskID, id))
	if OwnsFlat(svc, userID, id) {
		_ = svc.Delete(id)
	}
}

// legacyID says whether id could name an attachment kept flat in the storage
// directory: those were named by the server, in base62, or before that by a
// slug, never with a dot. The flat store is the storage directory itself,
// where the SQLite database lives by default, and an attachment kept without
// data keeps the id its caller gave it: without this check, such an id as
// agentrq.db would read or delete the database.
func legacyID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

type service struct {
	baseDir string
	nested  bool
}

func New(baseDir string) (Service, error) {
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, err
	}
	return &service{baseDir: baseDir}, nil
}

// NewNested is New for ids that are slash-separated paths, such as a skill
// file's w-<workspace>/skill-<skill>/<file>. Each segment is still checked
// like a flat id, so an id cannot traverse.
func NewNested(baseDir string) (Service, error) {
	if err := os.MkdirAll(baseDir, 0755); err != nil {
		return nil, err
	}
	return &service{baseDir: baseDir, nested: true}, nil
}

func (s *service) Save(id string, dataBase64 string) error {
	data, err := base64.StdEncoding.DecodeString(dataBase64)
	if err != nil {
		return fmt.Errorf("decode base64: %w", err)
	}
	return s.saveRaw(id, data, "")
}

func (s *service) saveRaw(id string, data []byte, _ string) error {
	path, err := s.fullPath(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

func (s *service) Load(id string) (string, error) {
	data, err := s.LoadRaw(id)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

// LoadRaw reads through an os.Root on the base directory, so that on top of
// the id checks, no path and no symlink can reach a file outside it: some of
// these files are served to anyone holding a link.
func (s *service) LoadRaw(id string) ([]byte, error) {
	if _, err := s.fullPath(id); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.baseDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.ReadFile(filepath.FromSlash(id))
}

func (s *service) Delete(id string) error {
	path, err := s.fullPath(id)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	// Drop the directories the id left empty; os.Remove refuses a full one.
	for dir := filepath.Dir(path); dir != filepath.Clean(s.baseDir); dir = filepath.Dir(dir) {
		if os.Remove(dir) != nil {
			break
		}
	}
	return nil
}

// fullPath validates the ID and returns the absolute path within the base directory.
// It prevents path traversal by ensuring the ID is a simple filename.
func (s *service) fullPath(id string) (string, error) {
	check := validID
	if s.nested {
		check = validKey
	}
	if err := check(id); err != nil {
		return "", err
	}
	return filepath.Join(s.baseDir, filepath.FromSlash(id)), nil
}

// validID accepts a flat name only, on every store, so an id cannot traverse.
func validID(id string) error {
	if id == "" || id == "." || id == ".." {
		return errInvalidID
	}
	if filepath.Base(id) != id {
		return fmt.Errorf("%w: path traversal detected or invalid format", errInvalidID)
	}
	return nil
}

// validKey accepts a slash-separated path of ids that validID accepts.
func validKey(key string) error {
	for _, seg := range strings.Split(key, "/") {
		if err := validID(seg); err != nil {
			return err
		}
	}
	return nil
}
