package cmd

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/SuperMarioYL/survmap/internal/session"
)

// TestNormalizePaths_CanonicalizesRelativeSpellings locks the path-canonicalization
// contract: every repo-relative edit path must come out canonical, so spelling
// variants of the same file share one claim set and hit the real HEAD tree
// entry. Reproduced on v0.2.0: "./main.go" and "internal/../main.go" passed
// through verbatim and scored the file 0/5 — 100% churn — while the identical
// session recorded as "main.go" scored 4/5.
func TestNormalizePaths_CanonicalizesRelativeSpellings(t *testing.T) {
	turns := []session.Turn{{
		ID: "t1",
		Edits: []session.FileEdit{
			{Path: "./main.go", Tool: "Write"},
			{Path: "internal/sub/../util.go", Tool: "Edit"},
			{Path: "main.go", Tool: "Edit"},
		},
	}}
	got := normalizePaths("/repo", turns)
	paths := []string{
		got[0].Edits[0].Path,
		got[0].Edits[1].Path,
		got[0].Edits[2].Path,
	}
	want := []string{"main.go", "internal/util.go", "main.go"}
	for i := range want {
		if paths[i] != want[i] {
			t.Fatalf("path[%d] = %q, want %q (non-canonical spellings must resolve)", i, paths[i], want[i])
		}
	}
	if paths[0] != paths[2] {
		t.Fatalf("spelling variants of the same file normalized differently: %q vs %q", paths[0], paths[2])
	}
}

// TestNormalizePaths_AbsoluteInsideRepoStaysRelative guards the existing
// absolute-path behavior while the relative canonicalization lands.
func TestNormalizePaths_AbsoluteInsideRepoStaysRelative(t *testing.T) {
	root := t.TempDir()
	turns := []session.Turn{{
		ID:    "t1",
		Edits: []session.FileEdit{{Path: filepath.Join(root, "main.go"), Tool: "Write"}},
	}}
	got := normalizePaths(root, turns)
	if got[0].Edits[0].Path != "main.go" {
		t.Fatalf("absolute path inside repo = %q, want main.go", got[0].Edits[0].Path)
	}
}

// TestNormalizePaths_SymlinkedRootBothDirections locks the v0.5.0 fix: a repo
// reached through a symlinked root and an edit recorded through either spelling
// of that root must resolve to the same repo-relative path, including a file
// that no longer exists on disk.
func TestNormalizePaths_SymlinkedRootBothDirections(t *testing.T) {
	realRoot := t.TempDir()
	linkRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	cases := []struct {
		name, root, edit, want string
	}{
		{"symlink root with real edit path", linkRoot, filepath.Join(realRoot, "main.go"), "main.go"},
		{"real root with symlinked edit path", realRoot, filepath.Join(linkRoot, "main.go"), "main.go"},
		{"deleted file under symlinked root", linkRoot, filepath.Join(linkRoot, "deleted.go"), "deleted.go"},
		{"deleted file in subdir under symlink", realRoot, filepath.Join(linkRoot, "sub", "deleted.go"), "sub/deleted.go"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			turns := []session.Turn{{ID: "t1", Edits: []session.FileEdit{{Path: tc.edit, Tool: "Write"}}}}
			got := normalizePaths(tc.root, turns)
			if got[0].Edits[0].Path != tc.want {
				t.Fatalf("path = %q, want %q", got[0].Edits[0].Path, tc.want)
			}
		})
	}
}

// TestNormalizePaths_PreservesRepoRelativeDotDotName pins the edge case that a
// legitimate repo-relative file named "..foo" is not mistaken for an escape
// from the repo while "sub/../main.go" still canonicalizes to "main.go".
func TestNormalizePaths_PreservesRepoRelativeDotDotName(t *testing.T) {
	turns := []session.Turn{{ID: "t1", Edits: []session.FileEdit{
		{Path: "..foo", Tool: "Write"},
		{Path: "sub/../main.go", Tool: "Write"},
	}}}
	got := normalizePaths(t.TempDir(), turns)
	if got[0].Edits[0].Path != "..foo" {
		t.Fatalf("path = %q, want ..foo", got[0].Edits[0].Path)
	}
	if got[0].Edits[1].Path != "main.go" {
		t.Fatalf("path = %q, want main.go", got[0].Edits[1].Path)
	}
}

// TestRunScore_NonCanonicalRelativePathNotFalseChurn is the end-to-end
// regression for the v0.2.0 defect: a transcript recording the Write as
// "./main.go" must score exactly like the canonical "main.go" spelling
// instead of collapsing to 0/5 survived (100% churn).
func TestRunScore_NonCanonicalRelativePathNotFalseChurn(t *testing.T) {
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	headContent := "package main\n\nfunc kept() {}\n\nfunc main() {\n\tkept()\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(headContent), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Add("main.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit("init", &gogit.CommitOptions{
		Author: &object.Signature{Name: "t", Email: "t@example.com", When: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}

	scoreSession := func(t *testing.T, recordedPath string) (total, survived, churned int, status string) {
		t.Helper()
		transcript := `{"type":"assistant","timestamp":"2026-08-15T10:00:00Z","uuid":"u1","message":{"role":"assistant","content":[{"type":"tool_use","name":"Write","input":{"file_path":"` + recordedPath + `","content":"package main\n\nfunc kept() {}\n\nfunc main() {\n\tkept()\n}\n\nfunc fresh() {}\n"}}]}}
`
		sessionPath := filepath.Join(t.TempDir(), "session.jsonl")
		if err := os.WriteFile(sessionPath, []byte(transcript), 0o644); err != nil {
			t.Fatal(err)
		}
		// Score through the same pipeline runScore uses.
		turns, err := loadTurns(sessionPath)
		if err != nil {
			t.Fatal(err)
		}
		turns = normalizePaths(dir, turns)
		m, _, err := openAndScore(turns, dir)
		if err != nil {
			t.Fatal(err)
		}
		return m.TotalAdded, m.TotalSurvived, m.TotalChurned, string(m.Turns[0].Status)
	}

	canonicalTotal, canonicalSurv, _, canonicalStatus := scoreSession(t, "main.go")
	dottedTotal, dottedSurv, dottedChurn, dottedStatus := scoreSession(t, "./main.go")
	if canonicalTotal != dottedTotal || canonicalSurv != dottedSurv || canonicalStatus != dottedStatus {
		t.Fatalf("path spelling changed the verdict: canonical %d/%d (%s) vs dotted %d/%d, churned=%d (%s)",
			canonicalSurv, canonicalTotal, canonicalStatus, dottedSurv, dottedTotal, dottedChurn, dottedStatus)
	}
	if dottedChurn != 1 {
		t.Fatalf("expected exactly the one absent line (func fresh) churned, got %d", dottedChurn)
	}
	if dottedSurv != 4 {
		t.Fatalf("expected the kept() block to survive (4/5), got %d", dottedSurv)
	}
}

// writeWriteSession writes a one-turn Write transcript recording filePath and
// returns the transcript path.
func writeWriteSession(t *testing.T, filePath, content string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"type":      "assistant",
		"timestamp": "2026-08-15T10:00:00Z",
		"uuid":      "u1",
		"message": map[string]any{
			"role": "assistant",
			"content": []map[string]any{{
				"type": "tool_use",
				"name": "Write",
				"input": map[string]any{
					"file_path": filePath,
					"content":   content,
				},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	sessionPath := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(sessionPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return sessionPath
}

// captureRunScore runs runScore with stdout redirected and returns what it
// printed.
func captureRunScore(t *testing.T, sessionPath, repoPath string) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	runErr := runScore(sessionPath, repoPath)
	os.Stdout = old
	w.Close()
	out, readErr := io.ReadAll(r)
	r.Close()
	if runErr != nil {
		t.Fatalf("runScore: %v", runErr)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	return string(out)
}

// tableBody drops the header line, whose session path differs between runs.
func tableBody(out string) string {
	if i := strings.Index(out, "\n"); i >= 0 {
		return out[i+1:]
	}
	return out
}

// TestRunScore_SymlinkedRepoPathMatchesCanonical is the v0.5.0 end-to-end
// regression: a repo reached through a symlink with an edit recorded under
// either the real or the symlinked absolute path must score exactly like the
// canonical repo-relative spelling instead of reporting 100% churn.
func TestRunScore_SymlinkedRepoPathMatchesCanonical(t *testing.T) {
	realRoot := t.TempDir()
	repo, err := gogit.PlainInit(realRoot, false)
	if err != nil {
		t.Fatal(err)
	}
	linkRoot := filepath.Join(t.TempDir(), "repo")
	if err := os.Symlink(realRoot, linkRoot); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	headContent := "package main\n\nfunc kept() {}\n\nfunc main() {\n\tkept()\n}\n"
	if err := os.WriteFile(filepath.Join(realRoot, "main.go"), []byte(headContent), 0o644); err != nil {
		t.Fatal(err)
	}
	w, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Add("main.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Commit("init", &gogit.CommitOptions{
		Author: &object.Signature{Name: "t", Email: "t@example.com", When: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}

	canonical := captureRunScore(t, writeWriteSession(t, "main.go", headContent), realRoot)
	for _, tc := range []struct {
		name        string
		sessionPath string
		repoPath    string
	}{
		{"symlinked edit path with real root", writeWriteSession(t, filepath.Join(linkRoot, "main.go"), headContent), realRoot},
		{"real edit path with symlinked root", writeWriteSession(t, filepath.Join(realRoot, "main.go"), headContent), linkRoot},
	} {
		out := captureRunScore(t, tc.sessionPath, tc.repoPath)
		if tableBody(out) != tableBody(canonical) {
			t.Fatalf("%s scored differently from canonical spelling:\n--- canonical ---\n%s\n--- got ---\n%s", tc.name, canonical, out)
		}
		if !strings.Contains(out, "4/4 lines survived (100.0%)") {
			t.Fatalf("%s: expected 4/4 lines survived (100.0%%):\n%s", tc.name, out)
		}
		if !strings.Contains(out, "0% of added lines were churn") {
			t.Fatalf("%s: expected 0%% churn:\n%s", tc.name, out)
		}
	}
}
