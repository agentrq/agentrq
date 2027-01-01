// Copyright 2027 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package addon

import (
	"time"

	"gorm.io/gorm"

	"github.com/agentrq/agentrq/backend/internal/repository/accountdeletions"
)

// Accounts is where the server's accounts are kept: an add-on gives its own
// with Parts.Accounts. It is rows and nothing more. Who may sign up, the
// license's seats, the region, the picture's copy, the first workspace, the
// events, the emails and every hook stay the server's, the same for any store.
//
// Each method runs its statements on the db it is given, which may be in a
// transaction of the server's, and starts none of its own. An account's id is
// the server's to choose, never changes and is never used again.
//
// Root is not in it. Its account is RootAccountID on every server, which the
// server answers for itself: no method is asked for its id or its address.
//
// A deleted account keeps its row for good, with nothing of the person in it.
// Only the methods that say so read it; to the others it is not there.
type Accounts interface {
	// Get reads an account; ErrNotFound when there is none.
	Get(db *gorm.DB, id int64) (Account, error)
	// List reads the accounts with these ids, in any order; one that is not
	// there is left out.
	List(db *gorm.DB, ids []int64) ([]Account, error)
	// ByEmail finds the account with exactly this address, and ByEmailFold
	// the one with it in any case; ErrNotFound when there is none.
	ByEmail(db *gorm.DB, email string) (Account, error)
	ByEmailFold(db *gorm.DB, email string) (Account, error)
	// Count counts the accounts, and CountEmails those of emails, given in
	// lower case, that an account has in any case: each address once.
	Count(db *gorm.DB) (int64, error)
	// IDs are the ids of up to limit accounts above after, ascending, for what
	// has to reach every one: read page by page until a short one.
	IDs(db *gorm.DB, after int64, limit int) ([]int64, error)
	CountEmails(db *gorm.DB, emails []string) (int64, error)

	// Create saves a new account as given. It fails when its id or its exact
	// address is taken, as a unique index on each makes it.
	Create(tx *gorm.DB, a Account) error
	// UpdateProfile writes a's Email, Name, Picture and UpdatedAt;
	// ErrNotFound when there is no such account. It must never insert one: a
	// sign-in under way would bring back an account deleted meanwhile.
	UpdateProfile(tx *gorm.DB, a Account) error
	// Lock holds the account's row, deleted or not, until tx ends, so that
	// another Lock of it waits; ErrNotFound when there is none.
	Lock(tx *gorm.DB, id int64) error

	// MarkDeleted deletes the account a.ID: it writes a's Email, which names
	// nobody, Name, Picture, UpdatedAt and DeletedAt to its row, which stays.
	// ErrNotFound when there is none, or it is deleted already.
	MarkDeleted(tx *gorm.DB, a Account) error
	// MarkCleared records on the deleted account a.ID that everything else
	// of it was deleted, at a.ClearedAt, and writes a's Email again.
	MarkCleared(tx *gorm.DB, a Account) error
	// Deleted reads a deleted account; ErrNotFound when there is none, or it
	// is not deleted.
	Deleted(db *gorm.DB, id int64) (Account, error)
	// DeletedSince reads the accounts deleted at since or later, by id; a
	// zero since reads them all. The server asks twice a minute, to refuse
	// their tokens: index the time.
	DeletedSince(db *gorm.DB, since time.Time) ([]Account, error)
}

// Account is an account as Accounts keeps it.
type Account struct {
	ID        int64
	CreatedAt time.Time
	UpdatedAt time.Time
	// Email is the address as its owner's sign-in gave it.
	Email string
	Name  string
	// Picture is a link, kept as given.
	Picture string
	// DeletedAt is when the account was deleted; nil while it is not.
	DeletedAt *time.Time
	// ClearedAt is when everything else of a deleted account was last
	// deleted; nil until that has finished once.
	ClearedAt *time.Time
}

// RootAccountID is the id of the server's root account, on every server.
const RootAccountID int64 = 1

// AccountsTable is the table earlier releases kept the accounts in. An add-on
// that keeps them moves its rows, deleted ones included and root's left out,
// then drops it, in one transaction that begins with Host.LockAccounts. The
// server never makes it and never drops it: with no add-on keeping accounts,
// only root has one, and whoever else the table holds is kept and not used.
const AccountsTable = "users"

// AccountsDeletedAt is when each of ids that is a deleted account was
// deleted; one that is not is left out. It reads on db, which may be a hook's
// transaction, such as WorkspaceDeleting's or AccountDeleted's, and answers
// whichever store keeps the accounts, also once the add-on that does is off.
// What a release from before this deletes while it still runs is recorded at
// the next start, move of the accounts or clearing.
func AccountsDeletedAt(db *gorm.DB, ids []int64) (map[int64]time.Time, error) {
	ds, err := accountdeletions.Of(db, ids)
	if err != nil {
		return nil, err
	}
	at := make(map[int64]time.Time, len(ds))
	for _, d := range ds {
		at[d.UserID] = d.DeletedAt
	}
	return at, nil
}

// Object is something an account has at its top level, as the ObjectCreated
// hook gives it: what lives inside one, such as a task, has none of its own.
type Object struct {
	Type ObjectType
	ID   int64
	// UserID is the account it belongs to.
	UserID int64
}

// ObjectType is the kind of an Object. A name keeps its meaning: an add-on
// may store it.
type ObjectType string

const (
	// ObjectWorkspace is a workspace, a fork too.
	ObjectWorkspace ObjectType = "workspace"
	ObjectMachine   ObjectType = "machine"
	ObjectPano      ObjectType = "pano"
	ObjectSkill     ObjectType = "skill"
	ObjectEvent     ObjectType = "event"
	ObjectWorkflow  ObjectType = "workflow"
	// ObjectHook is a hook's module an account added, and
	// ObjectHookRegistration one use of a hook, with a URL of its own. A
	// built-in hook is every account's, and no Object.
	ObjectHook             ObjectType = "hook"
	ObjectHookRegistration ObjectType = "hookRegistration"
)

// ObjectTypes lists every type of Object.
func ObjectTypes() []ObjectType {
	return []ObjectType{ObjectWorkspace, ObjectMachine, ObjectPano, ObjectSkill, ObjectEvent, ObjectWorkflow, ObjectHook, ObjectHookRegistration}
}
