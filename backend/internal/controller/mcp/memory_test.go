// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	entity "github.com/agentrq/agentrq/backend/internal/data/entity/crud"
	"github.com/agentrq/agentrq/backend/internal/service/mcp"
	mock_pubsub "github.com/agentrq/agentrq/backend/internal/service/mocks/pubsub"
	"github.com/agentrq/agentrq/backend/internal/service/skill"
	"github.com/golang/mock/gomock"
)

// A server with the memory tools wired to an in-memory store, so a save and the
// load that follows it exercise the same path a real agent takes.
type memoryStore struct {
	saved      map[string]string
	versions   map[string]int64
	saveIn     int64
	loadErr    error
	saveErr    error
	deleteErr  error
	loadName   string
	saveName   string
	deleteName string
}

func newMemoryServer(t *testing.T, store *memoryStore) *WorkspaceServer {
	t.Helper()
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	pubsubMock := mock_pubsub.NewMockService(ctrl)
	pubsubMock.EXPECT().Publish(gomock.Any(), gomock.Any()).AnyTimes()

	if store.saved == nil {
		store.saved = map[string]string{}
	}
	if store.versions == nil {
		store.versions = map[string]int64{}
	}
	return &WorkspaceServer{
		workspaceID: 100,
		pubsub:      pubsubMock,
		loadMemory: func(ctx context.Context, name string) (string, int64, bool, error) {
			store.loadName = name
			if store.loadErr != nil {
				return "", 0, false, store.loadErr
			}
			content, ok := store.saved[name]
			return content, store.versions[name], ok, nil
		},
		saveMemory: func(ctx context.Context, name, content string, version int64) (int64, error) {
			store.saveName = name
			store.saveIn = version
			if store.saveErr != nil {
				return 0, store.saveErr
			}
			store.saved[name] = content
			store.versions[name]++
			return store.versions[name], nil
		},
		deleteMemory: func(ctx context.Context, name string) (bool, error) {
			store.deleteName = name
			if store.deleteErr != nil {
				return false, store.deleteErr
			}
			if _, ok := store.saved[name]; !ok {
				return false, nil
			}
			delete(store.saved, name)
			return true, nil
		},
	}
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if len(res.Content) == 0 {
		t.Fatal("result carried no content")
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content is %T, not text", res.Content[0])
	}
	return text.Text
}

func TestSaveThenLoadMemory(t *testing.T) {
	store := &memoryStore{}
	ps := newMemoryServer(t, store)
	ctx := context.Background()

	saved, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Content: "# Index\n- deploys.md"})
	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if saved.IsError {
		t.Fatalf("saveMemory reported an error: %s", resultText(t, saved))
	}

	loaded, _, err := ps.handleLoadMemory(ctx, &mcp.CallToolRequest{}, LoadMemoryParams{})
	if err != nil {
		t.Fatalf("loadMemory: %v", err)
	}
	if got := resultText(t, loaded); got != "# Index\n- deploys.md" {
		t.Errorf("loaded %q", got)
	}
}

// With no name both tools work on the index, which is what makes a bare
// loadMemory() call the right first move in a task.
func TestMemoryToolsDefaultToTheIndex(t *testing.T) {
	store := &memoryStore{}
	ps := newMemoryServer(t, store)
	ctx := context.Background()

	if _, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Content: "x"}); err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if store.saveName != DefaultMemoryName {
		t.Errorf("saved under %q, want %q", store.saveName, DefaultMemoryName)
	}

	if _, _, err := ps.handleLoadMemory(ctx, &mcp.CallToolRequest{}, LoadMemoryParams{}); err != nil {
		t.Fatalf("loadMemory: %v", err)
	}
	if store.loadName != DefaultMemoryName {
		t.Errorf("loaded %q, want %q", store.loadName, DefaultMemoryName)
	}
}

func TestSaveMemoryOverwrites(t *testing.T) {
	store := &memoryStore{}
	ps := newMemoryServer(t, store)
	ctx := context.Background()

	for _, content := range []string{"first", "second"} {
		if _, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Name: "notes.md", Content: content}); err != nil {
			t.Fatalf("saveMemory: %v", err)
		}
	}

	if store.saved["notes.md"] != "second" {
		t.Errorf("got %q, want the later write", store.saved["notes.md"])
	}
}

// A memory nobody has written is the ordinary state of a fresh workspace.
// Answering with an error would teach agents to stop asking.
func TestLoadMemoryMissIsNotAnError(t *testing.T) {
	ps := newMemoryServer(t, &memoryStore{})

	res, _, err := ps.handleLoadMemory(context.Background(), &mcp.CallToolRequest{}, LoadMemoryParams{Name: "never-written.md"})

	if err != nil {
		t.Fatalf("loadMemory: %v", err)
	}
	if res.IsError {
		t.Fatalf("a miss must not be an error: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "never-written.md") || !strings.Contains(text, "memory save") {
		t.Errorf("a miss should name the memory and point at the fix; got %q", text)
	}
}

// Refused, not truncated: an agent told its memory is too large can decide what
// to drop, which is a judgement only it can make.
func TestSaveMemoryRefusesOversizedContent(t *testing.T) {
	store := &memoryStore{}
	ps := newMemoryServer(t, store)

	res, _, err := ps.handleSaveMemory(context.Background(), &mcp.CallToolRequest{}, SaveMemoryParams{
		Content: strings.Repeat("a", MaxMemoryBytes+1),
	})

	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if !res.IsError {
		t.Fatal("an oversized memory must be refused")
	}
	text := resultText(t, res)
	if !strings.Contains(text, "16384") {
		t.Errorf("the refusal should name the limit; got %q", text)
	}
	if len(store.saved) != 0 {
		t.Error("nothing should have been stored")
	}
}

func TestSaveMemoryAcceptsContentExactlyAtTheLimit(t *testing.T) {
	store := &memoryStore{}
	ps := newMemoryServer(t, store)

	res, _, err := ps.handleSaveMemory(context.Background(), &mcp.CallToolRequest{}, SaveMemoryParams{
		Name: "big.md", Content: strings.Repeat("a", MaxMemoryBytes),
	})

	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if res.IsError {
		t.Fatalf("the limit itself must be allowed: %s", resultText(t, res))
	}
	if len(store.saved["big.md"]) != MaxMemoryBytes {
		t.Error("content at the limit should be stored whole")
	}
}

// The cap counts bytes, not characters: 16k multi-byte characters is far more
// than 16 KiB, and letting it through would overflow what the column holds.
func TestSaveMemoryCountsBytesNotCharacters(t *testing.T) {
	ps := newMemoryServer(t, &memoryStore{})

	res, _, err := ps.handleSaveMemory(context.Background(), &mcp.CallToolRequest{}, SaveMemoryParams{
		Content: strings.Repeat("é", MaxMemoryBytes-10),
	})

	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if !res.IsError {
		t.Error("content under the character count but over the byte cap must be refused")
	}
}

func TestMemoryNamesThatMustBeRefused(t *testing.T) {
	ps := newMemoryServer(t, &memoryStore{})
	ctx := context.Background()

	for _, tc := range []struct{ name, why string }{
		{strings.Repeat("n", MaxMemoryNameLength+1) + ".md", "longer than the column"},
		{"notes/deploys.md", "a path separator"},
		{"0ZzhYQG2qt/memory.md", "a workspace id one character short"},
		{"0ZzhYQG2qtl/notes/deploys.md", "a path after a workspace id"},
		{"0ZzhYQG2qtl/release notes.md", "an unusable name after a workspace id"},
		{`notes\deploys.md`, "a windows path separator"},
		{"notes\x00.md", "a control character"},
		{"release notes.md", "a space"},
		{"release_notes.md", "an underscore rather than a hyphen"},
		{"-deploys.md", "a leading hyphen"},
		{"deploys-.md", "a trailing hyphen"},
		{"release--notes.md", "a doubled hyphen"},
		{"deploys", "no .md suffix"},
		{"deploys.txt", "the wrong suffix"},
		{".md", "nothing but a suffix"},
	} {
		save, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Name: tc.name, Content: "x"})
		if err != nil {
			t.Fatalf("%s: %v", tc.why, err)
		}
		if !save.IsError {
			t.Errorf("saveMemory accepted a name with %s: %q", tc.why, tc.name)
		}

		// Refused on the way in as well, so a name that could never be written
		// is not silently a miss on read.
		load, _, err := ps.handleLoadMemory(ctx, &mcp.CallToolRequest{}, LoadMemoryParams{Name: tc.name})
		if err != nil {
			t.Fatalf("%s: %v", tc.why, err)
		}
		if !load.IsError {
			t.Errorf("loadMemory accepted a name with %s: %q", tc.why, tc.name)
		}
	}
}

func TestMemoryNameAtTheLimitIsAccepted(t *testing.T) {
	store := &memoryStore{}
	ps := newMemoryServer(t, store)
	name := strings.Repeat("n", MaxMemoryNameLength-3) + ".md"

	res, _, err := ps.handleSaveMemory(context.Background(), &mcp.CallToolRequest{}, SaveMemoryParams{Name: name, Content: "x"})

	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if res.IsError {
		t.Fatalf("a name at the limit must be allowed: %s", resultText(t, res))
	}
}

// Case is folded rather than refused, so the three spellings an agent might
// reach for are one memory instead of three that each look like the only one.
func TestMemoryNamesAreFoldedToOne(t *testing.T) {
	store := &memoryStore{}
	ps := newMemoryServer(t, store)
	ctx := context.Background()

	for i, spelling := range []string{"MEMORY.md", "Memory.md", "memory.md", "  MEMORY.md  "} {
		res, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{
			Name: spelling, Content: fmt.Sprintf("write %d", i),
		})
		if err != nil {
			t.Fatalf("%s: %v", spelling, err)
		}
		if res.IsError {
			t.Fatalf("%s must be accepted: %s", spelling, resultText(t, res))
		}
		if store.saveName != DefaultMemoryName {
			t.Errorf("%s stored as %q, want %q", spelling, store.saveName, DefaultMemoryName)
		}
	}

	// One memory, holding the last thing written to it — not four.
	if len(store.saved) != 1 {
		t.Errorf("expected one memory, got %d: %v", len(store.saved), store.saved)
	}
	if store.saved[DefaultMemoryName] != "write 3" {
		t.Errorf("got %q, want the last write", store.saved[DefaultMemoryName])
	}
}

// The same folding on the way in, so a load finds what a differently-spelled
// save stored.
func TestLoadMemoryFoldsTheNameToo(t *testing.T) {
	store := &memoryStore{saved: map[string]string{"release-notes.md": "what shipped"}}
	ps := newMemoryServer(t, store)

	res, _, err := ps.handleLoadMemory(context.Background(), &mcp.CallToolRequest{}, LoadMemoryParams{
		Name: "Release-Notes.MD",
	})

	if err != nil {
		t.Fatalf("loadMemory: %v", err)
	}
	if got := resultText(t, res); got != "what shipped" {
		t.Errorf("got %q", got)
	}
}

func TestMemoryNamesThatAreAccepted(t *testing.T) {
	ctx := context.Background()

	for _, name := range []string{
		"memory.md",
		"deploys.md",
		"release-notes.md",
		"a-b-c-d.md",
		"api2.md",
		"2024-review.md",
	} {
		store := &memoryStore{}
		ps := newMemoryServer(t, store)

		res, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Name: name, Content: "x"})

		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if res.IsError {
			t.Errorf("%s must be accepted: %s", name, resultText(t, res))
		}
	}
}

func TestDeleteMemoryRemovesWhatWasSaved(t *testing.T) {
	store := &memoryStore{saved: map[string]string{"notes.md": "keep this"}}
	ps := newMemoryServer(t, store)
	ctx := context.Background()

	res, _, err := ps.handleDeleteMemory(ctx, &mcp.CallToolRequest{}, DeleteMemoryParams{Name: "notes.md"})
	if err != nil {
		t.Fatalf("deleteMemory: %v", err)
	}
	if res.IsError {
		t.Fatalf("deleteMemory reported an error: %s", resultText(t, res))
	}
	if _, ok := store.saved["notes.md"]; ok {
		t.Error("the memory should have been removed")
	}

	loaded, _, err := ps.handleLoadMemory(ctx, &mcp.CallToolRequest{}, LoadMemoryParams{Name: "notes.md"})
	if err != nil {
		t.Fatalf("loadMemory: %v", err)
	}
	if loaded.IsError {
		t.Fatalf("a load after delete should miss, not error: %s", resultText(t, loaded))
	}
}

// Deleting a name nobody wrote under ends in the state the caller wanted, so
// it must not read as a failure.
func TestDeleteMemoryMissIsNotAnError(t *testing.T) {
	ps := newMemoryServer(t, &memoryStore{})

	res, _, err := ps.handleDeleteMemory(context.Background(), &mcp.CallToolRequest{}, DeleteMemoryParams{Name: "never-written.md"})

	if err != nil {
		t.Fatalf("deleteMemory: %v", err)
	}
	if res.IsError {
		t.Fatalf("a miss must not be an error: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.Contains(text, "never-written.md") {
		t.Errorf("a miss should name the memory; got %q", text)
	}
}

func TestDeleteMemoryDefaultsToTheIndex(t *testing.T) {
	store := &memoryStore{saved: map[string]string{DefaultMemoryName: "x"}}
	ps := newMemoryServer(t, store)

	if _, _, err := ps.handleDeleteMemory(context.Background(), &mcp.CallToolRequest{}, DeleteMemoryParams{}); err != nil {
		t.Fatalf("deleteMemory: %v", err)
	}
	if store.deleteName != DefaultMemoryName {
		t.Errorf("deleted %q, want %q", store.deleteName, DefaultMemoryName)
	}
}

// The same folding as save/load, so a differently-spelled delete still finds
// the memory a save stored.
func TestDeleteMemoryFoldsTheNameToo(t *testing.T) {
	store := &memoryStore{saved: map[string]string{"release-notes.md": "what shipped"}}
	ps := newMemoryServer(t, store)

	if _, _, err := ps.handleDeleteMemory(context.Background(), &mcp.CallToolRequest{}, DeleteMemoryParams{Name: "Release-Notes.MD"}); err != nil {
		t.Fatalf("deleteMemory: %v", err)
	}
	if store.deleteName != "release-notes.md" {
		t.Errorf("deleted %q, want the folded name", store.deleteName)
	}
}

func TestDeleteMemoryRefusesAnUnusableName(t *testing.T) {
	ps := newMemoryServer(t, &memoryStore{})

	res, _, err := ps.handleDeleteMemory(context.Background(), &mcp.CallToolRequest{}, DeleteMemoryParams{Name: "release notes.md"})

	if err != nil {
		t.Fatalf("deleteMemory: %v", err)
	}
	if !res.IsError {
		t.Error("an unusable name must be refused")
	}
}

func TestMemoryToolsReportStorageFailures(t *testing.T) {
	ctx := context.Background()

	t.Run("save", func(t *testing.T) {
		ps := newMemoryServer(t, &memoryStore{saveErr: errors.New("memory store unavailable")})

		res, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Content: "x"})

		if err != nil {
			t.Fatalf("saveMemory: %v", err)
		}
		// The agent has to hear that its notes did not land; reporting success
		// would leave it trusting a memory that was never written.
		if !res.IsError || !strings.Contains(resultText(t, res), "memory store unavailable") {
			t.Errorf("got %q", resultText(t, res))
		}
	})

	t.Run("load", func(t *testing.T) {
		ps := newMemoryServer(t, &memoryStore{loadErr: errors.New("memory store unavailable")})

		res, _, err := ps.handleLoadMemory(ctx, &mcp.CallToolRequest{}, LoadMemoryParams{})

		if err != nil {
			t.Fatalf("loadMemory: %v", err)
		}
		// Distinct from a miss: "nothing saved yet" and "could not read" call
		// for different responses from the agent.
		if !res.IsError || !strings.Contains(resultText(t, res), "memory store unavailable") {
			t.Errorf("got %q", resultText(t, res))
		}
	})

	t.Run("delete", func(t *testing.T) {
		ps := newMemoryServer(t, &memoryStore{deleteErr: errors.New("memory store unavailable")})

		res, _, err := ps.handleDeleteMemory(ctx, &mcp.CallToolRequest{}, DeleteMemoryParams{})

		if err != nil {
			t.Fatalf("deleteMemory: %v", err)
		}
		// Distinct from a miss: "nothing to remove" and "could not delete" call
		// for different responses from the agent.
		if !res.IsError || !strings.Contains(resultText(t, res), "memory store unavailable") {
			t.Errorf("got %q", resultText(t, res))
		}
	})
}

// A server built without the memory funcs must say so rather than panic — the
// tools are registered unconditionally, so a server assembled without them is a
// wiring mistake that should surface as a message.
func TestMemoryToolsWithoutStorage(t *testing.T) {
	ctrl := gomock.NewController(t)
	t.Cleanup(ctrl.Finish)
	pubsubMock := mock_pubsub.NewMockService(ctrl)
	pubsubMock.EXPECT().Publish(gomock.Any(), gomock.Any()).AnyTimes()
	ps := &WorkspaceServer{workspaceID: 100, pubsub: pubsubMock}
	ctx := context.Background()

	load, _, err := ps.handleLoadMemory(ctx, &mcp.CallToolRequest{}, LoadMemoryParams{})
	if err != nil {
		t.Fatalf("loadMemory: %v", err)
	}
	if !load.IsError {
		t.Error("loadMemory should report that memory is unavailable")
	}

	save, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Content: "x"})
	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if !save.IsError {
		t.Error("saveMemory should report that memory is unavailable")
	}

	del, _, err := ps.handleDeleteMemory(ctx, &mcp.CallToolRequest{}, DeleteMemoryParams{})
	if err != nil {
		t.Fatalf("deleteMemory: %v", err)
	}
	if !del.IsError {
		t.Error("deleteMemory should report that memory is unavailable")
	}
}

// A configured limit is the one enforced, and the one the tools advertise.
func TestConfiguredLimitsAreEnforcedAndAdvertised(t *testing.T) {
	MaxMemoryBytes, skill.MaxSkillFileBytes, skill.MaxFiles = 40*1024, 128*1024, 10
	t.Cleanup(func() {
		MaxMemoryBytes, skill.MaxSkillFileBytes, skill.MaxFiles = DefaultMaxMemoryBytes, skill.DefaultMaxSkillFileBytes, skill.DefaultMaxFiles
	})

	ps := newMemoryServer(t, &memoryStore{})
	res, _, err := ps.handleSaveMemory(context.Background(), &mcp.CallToolRequest{}, SaveMemoryParams{
		Content: strings.Repeat("a", 40*1024+1),
	})
	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if text := resultText(t, res); !res.IsError || !strings.Contains(text, "40960 bytes (40 KiB)") {
		t.Errorf("refusal should name the configured limit; got %q", text)
	}

	// The limits are in each action's help, which is built when it is asked.
	for topic, w := range map[string]string{
		"memory.save": "at most 40 KiB",
		"skills.save": "SKILL.md 128 KiB, other files 64 KiB, UTF-8 text only, 10 files per skill",
	} {
		res, _, _ := ps.handleHelp(context.Background(), nil, HelpParams{Action: topic})
		if text := resultText(t, res); !strings.Contains(text, w) {
			t.Errorf("help for %s %q should contain %q", topic, text, w)
		}
	}
}

// load shows the version beside the memory, in a block of its own so the
// first block is the memory exactly as saved.
func TestLoadMemoryShowsItsVersion(t *testing.T) {
	store := &memoryStore{saved: map[string]string{"memory.md": "# Index"}, versions: map[string]int64{"memory.md": 7}}
	ps := newMemoryServer(t, store)

	res, _, err := ps.handleLoadMemory(context.Background(), &mcp.CallToolRequest{}, LoadMemoryParams{})
	if err != nil {
		t.Fatalf("loadMemory: %v", err)
	}
	if got := resultText(t, res); got != "# Index" {
		t.Errorf("the first block is %q, want the memory alone", got)
	}
	if len(res.Content) != 2 {
		t.Fatalf("load returned %d blocks, want the memory and its version", len(res.Content))
	}
	if got := res.Content[1].(*mcp.TextContent).Text; got != `Version 7: send "version": 7 with memory save.` {
		t.Errorf("the version block is %q", got)
	}
}

// A memory built at load, like a team's index, offers no version to save
// with: it points at the memory to change instead.
func TestLoadMemoryOffersNoVersionForABuiltMemory(t *testing.T) {
	store := &memoryStore{saved: map[string]string{"memory.md": "the index"}, versions: map[string]int64{"memory.md": BuiltMemoryVersion}}
	ps := newMemoryServer(t, store)

	res, _, err := ps.handleLoadMemory(context.Background(), &mcp.CallToolRequest{}, LoadMemoryParams{})
	if err != nil || res.IsError {
		t.Fatalf("loadMemory: %v", err)
	}
	if got := resultText(t, res); got != "the index" {
		t.Errorf("the first block is %q, want the memory alone", got)
	}
	if len(res.Content) != 2 {
		t.Fatalf("load returned %d blocks", len(res.Content))
	}
	if got := res.Content[1].(*mcp.TextContent).Text; strings.Contains(got, "Version") || !strings.Contains(got, "never saved") {
		t.Errorf("the second block is %q", got)
	}
}

// save hands on the version the agent read, and says the new one.
func TestSaveMemorySendsTheVersionItRead(t *testing.T) {
	store := &memoryStore{saved: map[string]string{"memory.md": "old"}, versions: map[string]int64{"memory.md": 3}}
	ps := newMemoryServer(t, store)

	res, _, err := ps.handleSaveMemory(context.Background(), &mcp.CallToolRequest{}, SaveMemoryParams{Content: "new", Version: 3})
	if err != nil {
		t.Fatalf("saveMemory: %v", err)
	}
	if store.saveIn != 3 {
		t.Errorf("the store was asked to save on version %d, want 3", store.saveIn)
	}
	if got := resultText(t, res); got != `Saved "memory.md" (3 bytes), now at version 4.` {
		t.Errorf("save answered %q", got)
	}
}

// A refused save tells the agent what happened and how to keep both agents'
// learnings: load again, merge, retry.
func TestSaveMemoryExplainsARefusal(t *testing.T) {
	for _, tc := range []struct {
		name    string
		err     error
		version int64
		want    string
	}{
		{"changed since it was read", entity.ErrVersionConflict, 2, `memory "memory.md" has changed since version 2, probably saved by another agent. Load it again, merge your change into what is there now, and save with the new version.`},
		{"created by another agent first", entity.ErrVersionConflict, 0, `memory "memory.md" already exists. Load it, merge your change into what is there, and save with the version load shows.`},
		{"deleted since it was read", entity.ErrNotFound, 2, `memory "memory.md" was deleted since you read it. Save it without a version to create it again.`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := newMemoryServer(t, &memoryStore{saveErr: tc.err})
			res, _, err := ps.handleSaveMemory(context.Background(), &mcp.CallToolRequest{}, SaveMemoryParams{Content: "x", Version: tc.version})
			if err != nil {
				t.Fatalf("saveMemory: %v", err)
			}
			if !res.IsError {
				t.Error("a refused save was not reported as an error")
			}
			if got := resultText(t, res); got != tc.want {
				t.Errorf("save answered %q, want %q", got, tc.want)
			}
		})
	}
}

// A teammate's memory, as a team's index lists it, is named by its
// workspace's id: the id keeps its case, the name is folded, and an empty
// name is the index.
func TestMemoryNamesMayStartWithAWorkspaceID(t *testing.T) {
	store := &memoryStore{saved: map[string]string{"0ZzhYQG2qtl/memory.md": "theirs"}}
	ps := newMemoryServer(t, store)
	ctx := context.Background()

	for _, spelling := range []string{"0ZzhYQG2qtl/Memory.MD", " 0ZzhYQG2qtl/ ", "0ZzhYQG2qtl/memory.md"} {
		res, _, err := ps.handleLoadMemory(ctx, &mcp.CallToolRequest{}, LoadMemoryParams{Name: spelling})
		if err != nil {
			t.Fatalf("%q: %v", spelling, err)
		}
		if store.loadName != "0ZzhYQG2qtl/memory.md" || resultText(t, res) != "theirs" {
			t.Errorf("%q loaded %q: %q", spelling, store.loadName, resultText(t, res))
		}
	}
	res, _, err := ps.handleSaveMemory(ctx, &mcp.CallToolRequest{}, SaveMemoryParams{Name: "0ZzhYQG2qtl/Deploys.md", Content: "x"})
	if err != nil || res.IsError || store.saveName != "0ZzhYQG2qtl/deploys.md" {
		t.Errorf("save: %v %v %q", err, res.IsError, store.saveName)
	}
}
