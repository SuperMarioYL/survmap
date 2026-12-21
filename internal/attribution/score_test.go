package attribution

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	gogit "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/SuperMarioYL/survmap/internal/git"
	"github.com/SuperMarioYL/survmap/internal/session"
)

// --- pure scoring unit tests ---

func bl(lines ...string) []git.BlameLine {
	out := make([]git.BlameLine, len(lines))
	for i, ln := range lines {
		out[i] = git.BlameLine{LineNo: i + 1, CommitSHA: "HEADSHA", Content: ln}
	}
	return out
}

func TestScoreAgainstHEAD_AllSurvived(t *testing.T) {
	turns := []session.Turn{{
		ID: "t1",
		Edits: []session.FileEdit{{
			Path: "a.go", Tool: "Write",
			AddedLines: []string{"package main", "func a() {}", "func b() {}"},
		}},
	}}
	head := map[string][]git.BlameLine{"a.go": bl("package main", "func a() {}", "func b() {}")}
	m := ScoreAgainstHEAD(turns, head, "HEADSHA")
	if m.TotalSurvived != 3 || m.TotalChurned != 0 {
		t.Fatalf("got survived=%d churned=%d, want 3/0", m.TotalSurvived, m.TotalChurned)
	}
	if m.Turns[0].Status != StatusSurvived {
		t.Fatalf("status=%s want survived", m.Turns[0].Status)
	}
	if m.ProductiveTurns != 1 || m.WastedTurns != 0 {
		t.Fatalf("productive/wasted=%d/%d want 1/0", m.ProductiveTurns, m.WastedTurns)
	}
}

func TestScoreAgainstHEAD_AllChurned_FileGone(t *testing.T) {
	turns := []session.Turn{{
		ID: "t1",
		Edits: []session.FileEdit{{
			Path: "gone.go", Tool: "Write",
			AddedLines: []string{"func x() {}", "func y() {}"},
		}},
	}}
	// File absent at HEAD: nil blame => everything churned.
	head := map[string][]git.BlameLine{"gone.go": nil}
	m := ScoreAgainstHEAD(turns, head, "HEADSHA")
	if m.TotalSurvived != 0 || m.TotalChurned != 2 {
		t.Fatalf("got survived=%d churned=%d, want 0/2", m.TotalSurvived, m.TotalChurned)
	}
	if m.Turns[0].Status != StatusChurned {
		t.Fatalf("status=%s want churned", m.Turns[0].Status)
	}
	if m.WastedTurns != 1 {
		t.Fatalf("wasted=%d want 1", m.WastedTurns)
	}
}

func TestScoreAgainstHEAD_Partial(t *testing.T) {
	turns := []session.Turn{{
		ID: "t1",
		Edits: []session.FileEdit{{
			Path: "a.go", Tool: "Write",
			AddedLines: []string{"func kept() {}", "func gone() {}", "func also() {}"},
		}},
	}}
	// Only "func kept() {}" and "func also() {}" survive at HEAD.
	head := map[string][]git.BlameLine{"a.go": bl("package main", "func kept() {}", "func also() {}")}
	m := ScoreAgainstHEAD(turns, head, "HEADSHA")
	if m.TotalSurvived != 2 || m.TotalChurned != 1 {
		t.Fatalf("got survived=%d churned=%d, want 2/1", m.TotalSurvived, m.TotalChurned)
	}
	if m.Turns[0].Status != StatusPartial {
		t.Fatalf("status=%s want partial", m.Turns[0].Status)
	}
	// The churned line should have LineNo -1 and no commit sha.
	for _, ev := range m.Turns[0].Evidence {
		if ev.Content == "func gone() {}" {
			if ev.Survived || ev.LineNo != -1 || ev.CommitSHA != "" {
				t.Fatalf("churned line evidence wrong: %+v", ev)
			}
		}
	}
}

func TestScoreAgainstHEAD_Ratio(t *testing.T) {
	turns := []session.Turn{
		{ID: "t1", Edits: []session.FileEdit{{Path: "a.go", Tool: "Write", AddedLines: []string{"s1", "s2", "c1"}}}},
		{ID: "t2", Edits: []session.FileEdit{{Path: "a.go", Tool: "Edit", AddedLines: []string{"c2", "c3"}}}},
	}
	head := map[string][]git.BlameLine{"a.go": bl("s1", "s2", "other")}
	m := ScoreAgainstHEAD(turns, head, "HEADSHA")
	// t1: s1,s2 survived, c1 churned (partial). t2: c2,c3 churned (churned).
	if m.TotalSurvived != 2 || m.TotalChurned != 3 {
		t.Fatalf("got %d/%d want 2/3", m.TotalSurvived, m.TotalChurned)
	}
	if got, want := m.SurvivalRatio, 2.0/5.0; got != want {
		t.Fatalf("ratio=%v want %v", got, want)
	}
	if m.ProductiveTurns != 1 || m.WastedTurns != 1 {
		t.Fatalf("productive/wasted=%d/%d want 1/1", m.ProductiveTurns, m.WastedTurns)
	}
}

func TestMatchInOrder_Dedup(t *testing.T) {
	// Two identical added lines but only one survives at HEAD.
	c := newHeadClaims(bl("x"))
	got := c.match([]string{"x", "x"})
	if got[0] != 0 || got[1] != -1 {
		t.Fatalf("got %v want [0 -1]", got)
	}
	// A later edit re-adding the same content cannot re-claim the head line.
	got = c.match([]string{"x"})
	if got[0] != -1 {
		t.Fatalf("re-claim got %v want [-1]", got)
	}
}

// --- end-to-end integration: real git repo + fake session ---

func TestScore_RealRepoEndToEnd(t *testing.T) {
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	// HEAD state: main.go has func kept() and func main(); func gone() absent.
	headContent := "package main\n\nimport \"fmt\"\n\nfunc kept() {\n\tfmt.Println(\"kept\")\n}\n\nfunc main() {\n\tkept()\n}\n"
	w, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBilly(w.Filesystem.Root(), "main.go", headContent); err != nil {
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

	// Session: one turn Wrote main.go with some lines that survive and one that
	// does not (func gone() is absent at HEAD).
	const transcript = `{"type":"assistant","timestamp":"2026-08-15T10:00:00Z","uuid":"u1","message":{"role":"assistant","content":[{"type":"tool_use","name":"Write","input":{"file_path":"main.go","content":"package main\n\nimport \"fmt\"\n\nfunc kept() {\n\tfmt.Println(\"kept\")\n}\n\nfunc gone() {\n\tfmt.Println(\"nope\")\n}\n\nfunc main() {\n\tkept()\n}\n"}}]}}
`
	turns, err := session.Parse(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 {
		t.Fatalf("got %d turns want 1", len(turns))
	}
	// The transcript path is absolute-ish? No, it's "main.go" (repo-relative).
	g, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Score(turns, g)
	if err != nil {
		t.Fatal(err)
	}
	// The func gone() block is absent at HEAD; its two substantive lines
	// ("func gone() {" and the Println) are churned. The bare "}" is formatting
	// noise and not scored.
	if m.TotalChurned != 2 {
		t.Fatalf("churned=%d want 2 (the func gone substantive lines)", m.TotalChurned)
	}
	if m.Turns[0].Status != StatusPartial {
		t.Fatalf("status=%s want partial", m.Turns[0].Status)
	}
	if m.TotalSurvived == 0 {
		t.Fatalf("expected some survived lines, got 0")
	}
	if m.HeadSHA == "" {
		t.Fatalf("HeadSHA empty")
	}
	// Survived lines must carry a HEAD line number and a commit sha.
	for _, ev := range m.Turns[0].Evidence {
		if ev.Survived && (ev.LineNo < 1 || ev.CommitSHA == "") {
			t.Fatalf("survived evidence missing line/sha: %+v", ev)
		}
	}
}

// TestScore_TwoTurnsInOneFunctionHaveNoPhantomChurn is the m1 end-to-end
// regression: two one-line edits inside the same function, whose final content
// is at HEAD, used to report 9 added lines per turn and "50% of added lines were
// churn" because each Edit's whole new_string was counted as added. Honest
// numbers are one added line per turn, both survived, zero churn.
func TestScore_TwoTurnsInOneFunctionHaveNoPhantomChurn(t *testing.T) {
	body1 := "func compute(a int) int {\n\tx := a + 1\n\ty := x * 2\n\tz := y - 3\n\treturn z\n}"
	body2 := strings.Replace(body1, "x := a + 1", "x := a + 2", 1)
	body3 := strings.Replace(body2, "y := x * 2", "y := x * 3", 1)

	editTurn := func(uuid, oldText, newText string) string {
		raw, err := json.Marshal(map[string]any{
			"type": "assistant",
			"uuid": uuid,
			"message": map[string]any{
				"role": "assistant",
				"content": []map[string]any{{
					"type": "tool_use",
					"name": "Edit",
					"input": map[string]any{
						"file_path":  "main.go",
						"old_string": oldText,
						"new_string": newText,
					},
				}},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	transcript := editTurn("u1", body1, body2) + "\n" + editTurn("u2", body2, body3) + "\n"

	turns, err := session.Parse(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 {
		t.Fatalf("got %d turns want 2", len(turns))
	}
	head := map[string][]git.BlameLine{"main.go": bl(strings.Split(body3, "\n")...)}
	m := ScoreAgainstHEAD(turns, head, "HEADSHA")

	if m.TotalAdded != 2 || m.TotalSurvived != 2 || m.TotalChurned != 0 {
		t.Fatalf("totals added/survived/churned = %d/%d/%d want 2/2/0 — unchanged context must not be added (or churned)",
			m.TotalAdded, m.TotalSurvived, m.TotalChurned)
	}
	for i, sc := range m.Turns {
		if sc.Status != StatusSurvived || sc.SurvivedLines != 1 {
			t.Fatalf("turn %d = %s survived=%d, want survived/1", i+1, sc.Status, sc.SurvivedLines)
		}
	}
}

// TestScore_BlameReadErrorIsFatal is the v0.5.0 regression: a repository whose
// HEAD commit or blob object cannot be read must fail scoring with an error
// instead of reporting the file as absent and scoring a 100% churn verdict.
func TestScore_BlameReadErrorIsFatal(t *testing.T) {
	headContent := "package main\n\nfunc kept() {}\n"
	turns := parseWriteTurns(t, "main.go", headContent)

	cases := []struct {
		name    string
		corrupt func(t *testing.T, dir string)
	}{
		{"missing HEAD commit object", func(t *testing.T, dir string) {
			repo, err := gogit.PlainOpen(dir)
			if err != nil {
				t.Fatal(err)
			}
			ref, err := repo.Head()
			if err != nil {
				t.Fatal(err)
			}
			removeLooseObject(t, dir, ref.Hash().String())
		}},
		{"missing blob object", func(t *testing.T, dir string) {
			repo, err := gogit.PlainOpen(dir)
			if err != nil {
				t.Fatal(err)
			}
			ref, err := repo.Head()
			if err != nil {
				t.Fatal(err)
			}
			commit, err := repo.CommitObject(ref.Hash())
			if err != nil {
				t.Fatal(err)
			}
			tree, err := commit.Tree()
			if err != nil {
				t.Fatal(err)
			}
			entry, err := tree.FindEntry("main.go")
			if err != nil {
				t.Fatal(err)
			}
			removeLooseObject(t, dir, entry.Hash.String())
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := commitFileRepo(t, headContent)
			tc.corrupt(t, dir)

			g, err := git.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			m, err := Score(turns, g)
			if err == nil {
				t.Fatalf("Score succeeded (survived=%d churned=%d) despite unreadable HEAD object; want error",
					m.TotalSurvived, m.TotalChurned)
			}
		})
	}
}

// TestScore_AbsentPathAtHEADStillChurned guards the absent-file path: a file
// genuinely missing from the HEAD tree must still score all lines churned
// without an error now that object read failures are fatal.
func TestScore_AbsentPathAtHEADStillChurned(t *testing.T) {
	dir := commitFileRepo(t, "package main\n")
	turns := parseWriteTurns(t, "deleted.go", "func gone() {}\nfunc alsoGone() {}\n")

	g, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Score(turns, g)
	if err != nil {
		t.Fatalf("Score returned error for a path absent at HEAD: %v", err)
	}
	if m.TotalAdded != 2 || m.TotalSurvived != 0 || m.TotalChurned != 2 {
		t.Fatalf("got added/survived/churned = %d/%d/%d want 2/0/2",
			m.TotalAdded, m.TotalSurvived, m.TotalChurned)
	}
	if m.Turns[0].Status != StatusChurned {
		t.Fatalf("status = %s want churned", m.Turns[0].Status)
	}
}

// TestScore_IntactRepoControl pins that an intact repository still scores its
// surviving lines without error.
func TestScore_IntactRepoControl(t *testing.T) {
	headContent := "package main\n\nconst a = 1\nconst b = 2\nconst c = 3\n\nfunc main() {\n\tuse(a, b, c)\n}\n"
	dir := commitFileRepo(t, headContent)
	turns := parseWriteTurns(t, "main.go", headContent)

	g, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Score(turns, g)
	if err != nil {
		t.Fatalf("Score on intact repo returned error: %v", err)
	}
	if m.TotalAdded != 6 || m.TotalSurvived != 6 || m.TotalChurned != 0 {
		t.Fatalf("got added/survived/churned = %d/%d/%d want 6/6/0",
			m.TotalAdded, m.TotalSurvived, m.TotalChurned)
	}
	if m.Turns[0].Status != StatusSurvived {
		t.Fatalf("status = %s want survived", m.Turns[0].Status)
	}
}

// commitFileRepo creates a temp git repo with main.go committed at HEAD and
// returns its worktree root.
func commitFileRepo(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	repo, err := gogit.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	w, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeBilly(w.Filesystem.Root(), "main.go", content); err != nil {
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
	return dir
}

// removeLooseObject deletes the loose object file for hash under .git/objects.
func removeLooseObject(t *testing.T, dir, hash string) {
	t.Helper()
	p := filepath.Join(dir, ".git", "objects", hash[:2], hash[2:])
	if err := os.Remove(p); err != nil {
		t.Fatalf("remove loose object %s: %v", hash, err)
	}
}

// parseWriteTurns parses a one-turn Write transcript recording filePath.
func parseWriteTurns(t *testing.T, filePath, content string) []session.Turn {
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
	turns, err := session.Parse(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 {
		t.Fatalf("got %d turns want 1", len(turns))
	}
	return turns
}

func writeBilly(root, rel, content string) error {
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return os.WriteFile(full, []byte(content), 0o644)
}

// TestScore_FailedToolResultEditIsNotATurn is the v0.5.0 end-to-end regression:
// a rejected Edit (tool_result is_error:true) must not become a turn that
// claims the HEAD line the later successful retry actually wrote. Honest
// verdict: 1 turn, 1/1 lines survived, 0 wasted turns, 0% churn.
func TestScore_FailedToolResultEditIsNotATurn(t *testing.T) {
	headContent := "package main\n\nfunc keep() {}\n\nfunc fresh() {}\n"
	dir := commitFileRepo(t, headContent)
	const transcript = `{"type":"assistant","timestamp":"2026-08-15T10:00:00Z","uuid":"u1","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_fail","name":"Edit","input":{"file_path":"main.go","old_string":"func missing() {}","new_string":"func fresh() {}"}}]}}
{"type":"user","timestamp":"2026-08-15T10:00:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fail","is_error":true,"content":"Error: String to replace not found in file."}]}}
{"type":"assistant","timestamp":"2026-08-15T10:01:00Z","uuid":"u2","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_ok","name":"Edit","input":{"file_path":"main.go","old_string":"func keep() {}","new_string":"func keep() {}\n\nfunc fresh() {}"}}]}}
{"type":"user","timestamp":"2026-08-15T10:01:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_ok","is_error":false,"content":"ok"}]}}
`
	turns, err := session.Parse(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 {
		t.Fatalf("got %d turns want 1 (the rejected Edit must be excluded)", len(turns))
	}
	g, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	m, err := Score(turns, g)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Turns) != 1 || m.TotalAdded != 1 || m.TotalSurvived != 1 || m.TotalChurned != 0 {
		t.Fatalf("turns/added/survived/churned = %d/%d/%d/%d want 1/1/1/0",
			len(m.Turns), m.TotalAdded, m.TotalSurvived, m.TotalChurned)
	}
	if m.WastedTurns != 0 || m.Turns[0].Status != StatusSurvived {
		t.Fatalf("wasted=%d status=%s want 0/survived", m.WastedTurns, m.Turns[0].Status)
	}
	if m.SurvivalRatio != 1.0 {
		t.Fatalf("survival ratio=%v want 1.0 (0%% churn)", m.SurvivalRatio)
	}
}

// TestScore_BOMTranscriptMatchesBomless is the v0.5.0 end-to-end regression:
// prepending a UTF-8 BOM to the shipped sample transcript must score exactly
// like the BOM-less file (2 turns, 10 added, 6 survived, 60.0%, 40% churn).
func TestScore_BOMTranscriptMatchesBomless(t *testing.T) {
	sampled, err := os.ReadFile(filepath.Join("..", "..", "examples", "sample.jsonl"))
	if err != nil {
		t.Fatalf("read sample transcript: %v", err)
	}
	head, err := os.ReadFile(filepath.Join("..", "..", "examples", "repo", "main.go"))
	if err != nil {
		t.Fatalf("read example repo file: %v", err)
	}
	dir := commitFileRepo(t, string(head))
	g, err := git.Open(dir)
	if err != nil {
		t.Fatal(err)
	}

	plainTurns, err := session.Parse(strings.NewReader(string(sampled)))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := Score(plainTurns, g)
	if err != nil {
		t.Fatal(err)
	}
	bomTurns, err := session.Parse(strings.NewReader("\ufeff" + string(sampled)))
	if err != nil {
		t.Fatal(err)
	}
	bom, err := Score(bomTurns, g)
	if err != nil {
		t.Fatal(err)
	}
	if len(bom.Turns) != 2 || bom.TotalAdded != 10 || bom.TotalSurvived != 6 || bom.TotalChurned != 4 || bom.WastedTurns != 1 {
		t.Fatalf("BOM score turns/added/survived/churned/wasted = %d/%d/%d/%d/%d want 2/10/6/4/1",
			len(bom.Turns), bom.TotalAdded, bom.TotalSurvived, bom.TotalChurned, bom.WastedTurns)
	}
	if bom.SurvivalRatio != 0.6 {
		t.Fatalf("BOM survival ratio=%v want 0.6", bom.SurvivalRatio)
	}
	if !reflect.DeepEqual(bom, plain) {
		t.Fatalf("BOM-prefixed sample scored differently from BOM-less:\n got=%+v\nwant=%+v", bom, plain)
	}
}
