// Copyright 2026 Contextual, Inc. https://agentrq.com
// This notice may not be modified or removed.
// SPDX-License-Identifier: AGPL-3.0-only OR LicenseRef-AgentRQ-Commercial

package skillimport

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// excludeManifest lists the repository's root skill with exclude.
func excludeManifest(exclude string) string {
	return `{"capabilities":{"skills":[{"id":"rusty","path":"SKILL.md","exclude":` + exclude + `}]}}`
}

func filePaths(sk Skill) []string {
	var out []string
	for _, f := range sk.Files {
		out = append(out, f.Path)
	}
	return out
}

// A manifest's exclude leaves files out before references are followed, so
// a file SKILL.md names stays out; SKILL.md itself is never excluded.
func TestFetch_ManifestExcludeLeavesFilesOut(t *testing.T) {
	root := "r-main/"
	gh := &fakeGitHub{commitStatus: http.StatusNotFound, tarball: buildTarball(t, []tarEntry{
		{name: root + ".agentrq/plugin.json", body: excludeManifest(`["checks/", "*.md", "*/fixtures/", "rules/*.txt"]`)},
		{name: root + "SKILL.md", body: skillMD("rusty", "d") + "See rules/, checks/run.sh, CHANGELOG.md and notes.md.\n"},
		{name: root + "CHANGELOG.md", body: "c"},
		{name: root + "notes.md", body: "n"},
		{name: root + "checks/run.sh", body: "echo"},
		{name: root + "checks/deep/README.md", body: "r"},
		{name: root + "rules/a.md", body: "a"},
		{name: root + "rules/b.txt", body: "b"},
		{name: root + "rules/fixtures/f.md", body: "f"},
		{name: root + "rules/deep/fixtures/kept.md", body: "k"},
	})}
	s, done := gh.server(t)
	defer done()

	res, err := s.Fetch(context.Background(), "https://github.com/a/r/tree/main", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skills) != 1 {
		t.Fatalf("skills: %+v, skipped %+v", res.Skills, res.Skipped)
	}
	if got, want := filePaths(res.Skills[0]), []string{"SKILL.md", "rules/a.md", "rules/deep/fixtures/kept.md"}; !slices.Equal(got, want) {
		t.Errorf("files %v, want %v", got, want)
	}
	var excluded []string
	for _, sk := range res.Skipped {
		if sk.Reason == "is excluded by .agentrq/plugin.json" && sk.Name == "rusty" {
			excluded = append(excluded, sk.Path)
		}
	}
	slices.Sort(excluded)
	if want := []string{"CHANGELOG.md", "checks/deep/README.md", "checks/run.sh", "notes.md", "rules/b.txt", "rules/fixtures/f.md"}; !slices.Equal(excluded, want) {
		t.Errorf("excluded %v, want %v; skipped %+v", excluded, want, res.Skipped)
	}
}

// An exclude that is not a valid pattern keeps the skill out, rather than
// importing it with the files it meant to leave out, and a listing says so.
func TestFetch_ManifestExcludeBadPattern(t *testing.T) {
	gh := &fakeGitHub{commitStatus: http.StatusNotFound, tarball: buildTarball(t, []tarEntry{
		{name: "r-main/.agentrq/plugin.json", body: excludeManifest(`["ok/", "[/"]`)},
		{name: "r-main/SKILL.md", body: skillMD("rusty", "d")},
	})}
	s, done := gh.server(t)
	defer done()

	const want = `"[/" in the exclude of .agentrq/plugin.json is not a valid pattern`
	res, err := s.Fetch(context.Background(), "https://github.com/a/r/tree/main", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skills) != 0 || len(res.Skipped) != 1 || res.Skipped[0] != (Skip{Name: "rusty", Reason: want}) {
		t.Fatalf("skills %+v, skipped %+v", res.Skills, res.Skipped)
	}
	res, err = s.List(context.Background(), "https://github.com/a/r/tree/main", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 1 || res.Candidates[0].Reason != want {
		t.Fatalf("candidates %+v", res.Candidates)
	}
}

// A chosen skill read file by file never downloads a file its exclude leaves
// out, even one SKILL.md references.
func TestFetch_ChosenSkillNeverReadsExcludedFiles(t *testing.T) {
	files := map[string]string{
		".agentrq/plugin.json": excludeManifest(`["checks/", "CHANGELOG.md"]`),
		"SKILL.md":             skillMD("rusty", "d") + "See checks/run.sh and CHANGELOG.md.\n",
		"rules/a.md":           "a",
		"checks/run.sh":        "echo",
		"CHANGELOG.md":         "c",
	}
	gh := &fakeGitHub{commitStatus: http.StatusNotFound, raw: files, treeBody: treeOf(t, files), tarball: []byte("xxxxxxxx")}
	s, done := gh.server(t)
	defer done()
	s.maxDownload = 5

	res, err := s.Fetch(context.Background(), "https://github.com/a/r/tree/main", []string{""}, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Skills) != 1 || !slices.Equal(filePaths(res.Skills[0]), []string{"SKILL.md", "rules/a.md"}) {
		t.Fatalf("skills %+v, skipped %+v", res.Skills, res.Skipped)
	}
	for _, r := range gh.requests {
		if strings.HasSuffix(r, "/checks/run.sh") || strings.HasSuffix(r, "/CHANGELOG.md") {
			t.Errorf("an excluded file was downloaded: %s", r)
		}
	}
}
