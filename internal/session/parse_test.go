package session

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestParseClaudeCodeSession pins the record shapes m1 supports end to end:
// Write contributes its whole content, an Edit contributes only the lines its
// new_string does not already carry in old_string.
func TestParseClaudeCodeSession(t *testing.T) {
	const transcript = `{"type":"user","message":{"role":"user","content":"add foo"}}
{"type":"assistant","timestamp":"2026-08-15T10:00:00Z","uuid":"u1","message":{"role":"assistant","content":[{"type":"text","text":"ok"},{"type":"tool_use","name":"Write","input":{"file_path":"main.go","content":"package main\n\nfunc foo() {}\nfunc gone() {}\n"}}]}}
{"type":"assistant","timestamp":"2026-08-15T10:01:00Z","uuid":"u2","message":{"role":"assistant","content":[{"type":"tool_use","name":"Edit","input":{"file_path":"main.go","old_string":"func gone() {}","new_string":"func gone() {}\nfunc extra() {}"}}]}}
`
	turns, err := Parse(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 {
		t.Fatalf("got %d turns want 2", len(turns))
	}
	if turns[0].ID != "u1" || len(turns[0].Edits) != 1 {
		t.Fatalf("turn0 wrong: %+v", turns[0])
	}
	want := []string{"package main", "", "func foo() {}", "func gone() {}"}
	if !equalStrings(turns[0].Edits[0].AddedLines, want) {
		t.Fatalf("turn0 added=%v want %v", turns[0].Edits[0].AddedLines, want)
	}
	if turns[0].Edits[0].LinesRemoved != 0 {
		t.Fatalf("Write LinesRemoved=%d want 0", turns[0].Edits[0].LinesRemoved)
	}
	// turn2 repeated func gone() as context: only func extra() is added.
	if turns[1].Edits[0].Tool != "Edit" {
		t.Fatalf("turn1 tool=%s want Edit", turns[1].Edits[0].Tool)
	}
	wantAdd := []string{"func extra() {}"}
	if !equalStrings(turns[1].Edits[0].AddedLines, wantAdd) {
		t.Fatalf("turn1 added=%v want %v", turns[1].Edits[0].AddedLines, wantAdd)
	}
	if turns[1].Edits[0].LinesRemoved != 0 {
		t.Fatalf("Edit LinesRemoved=%d want 0 (the replaced line survives in new_string)", turns[1].Edits[0].LinesRemoved)
	}
}

// TestParseEdit_ContextLinesAreNotAdded is the m1 regression: an Edit that
// changes one line inside a function body reports that one line, not the body.
// Before the fix AddedLines was splitLines(new_string), so a one-line change in
// a four-line body reported four added lines and the next turn's context copies
// became phantom churn in the scorer.
func TestParseEdit_ContextLinesAreNotAdded(t *testing.T) {
	oldBody := "func compute(a int) int {\n\tx := a + 1\n\ty := x * 2\n\treturn y\n}"
	newBody := strings.Replace(oldBody, "x := a + 1", "x := a + 2", 1)
	raw, err := json.Marshal(editInput{FilePath: "main.go", OldString: oldBody, NewString: newBody})
	if err != nil {
		t.Fatal(err)
	}
	fe, ok := parseEdit("Edit", raw)
	if !ok {
		t.Fatal("Edit with one changed line was dropped")
	}
	if !equalStrings(fe.AddedLines, []string{"\tx := a + 2"}) {
		t.Fatalf("added=%q want only the changed line", fe.AddedLines)
	}
	if fe.LinesAdded != 1 || fe.LinesRemoved != 1 {
		t.Fatalf("lines added/removed = %d/%d want 1/1", fe.LinesAdded, fe.LinesRemoved)
	}
}

// TestParseEdit_MultiEditDiffsEachPart asserts each MultiEdit part is diffed
// independently, including a part that only adds a line to an empty anchor.
func TestParseEdit_MultiEditDiffsEachPart(t *testing.T) {
	raw := json.RawMessage(`{"file_path":"a.go","edits":[
		{"old_string":"x := 1","new_string":"x := 2"},
		{"old_string":"y := 1","new_string":"y := 1"},
		{"old_string":"","new_string":"z := 3"}]}`)
	fe, ok := parseEdit("MultiEdit", raw)
	if !ok {
		t.Fatal("MultiEdit dropped")
	}
	if !equalStrings(fe.AddedLines, []string{"x := 2", "z := 3"}) {
		t.Fatalf("added=%q want the two introduced lines", fe.AddedLines)
	}
	if fe.LinesAdded != 2 || fe.LinesRemoved != 1 {
		t.Fatalf("lines added/removed = %d/%d want 2/1 (the no-op part contributes nothing)", fe.LinesAdded, fe.LinesRemoved)
	}
}

// TestParse_MultiEditParts covers the MultiEdit record path through Parse.
func TestParse_MultiEditParts(t *testing.T) {
	const transcript = `{"type":"assistant","uuid":"u1","message":{"role":"assistant","content":[{"type":"tool_use","name":"MultiEdit","input":{"file_path":"a.go","edits":[{"old_string":"a","new_string":"a\nb"},{"old_string":"","new_string":"c"}]}}]}}`
	turns, err := Parse(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || len(turns[0].Edits) != 1 {
		t.Fatalf("got %d turns / %d edits want 1/1", len(turns), len(turns[0].Edits))
	}
	if got := turns[0].Edits[0]; got.Path != "a.go" || got.Tool != "MultiEdit" || !equalStrings(got.AddedLines, []string{"b", "c"}) {
		t.Fatalf("unexpected edit: %+v", got)
	}
}

// TestParse_NotebookEdit: a cell replacement contributes its new source.
func TestParse_NotebookEdit(t *testing.T) {
	const transcript = `{"type":"assistant","uuid":"u1","message":{"role":"assistant","content":[{"type":"tool_use","name":"NotebookEdit","input":{"notebook_path":"nb.ipynb","new_source":"print(1)\nprint(2)"}}]}}`
	turns, err := Parse(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || len(turns[0].Edits) != 1 {
		t.Fatalf("got %d turns / %d edits want 1/1", len(turns), len(turns[0].Edits))
	}
	got := turns[0].Edits[0]
	if got.Path != "nb.ipynb" || !equalStrings(got.AddedLines, []string{"print(1)", "print(2)"}) {
		t.Fatalf("unexpected edit: %+v", got)
	}
}

// TestParse_SkipsNoOpAndForeignRecords: a no-op edit, a string-content
// assistant record, a non-mutating tool and a garbage line are skipped, and a
// valid record after them still parses.
func TestParse_SkipsNoOpAndForeignRecords(t *testing.T) {
	const transcript = `{"type":"user","message":{"role":"user","content":"hi"}}
not json at all
{"type":"assistant","uuid":"u1","message":{"role":"assistant","content":"just text"}}
{"type":"assistant","uuid":"u2","message":{"role":"assistant","content":[{"type":"tool_use","name":"Read","input":{"file_path":"a.go"}}]}}
{"type":"assistant","uuid":"u3","message":{"role":"assistant","content":[{"type":"tool_use","name":"Edit","input":{"file_path":"a.go","old_string":"same","new_string":"same"}}]}}
{"type":"assistant","timestamp":"2026-08-15T10:00:00Z","uuid":"u4","message":{"role":"assistant","content":[{"type":"tool_use","name":"Write","input":{"file_path":"b.go","content":"package b\n"}}]}}
`
	turns, err := Parse(strings.NewReader(transcript))
	if err != nil {
		t.Fatalf("a stray line must not abort the transcript: %v", err)
	}
	if len(turns) != 1 {
		t.Fatalf("got %d turns want 1 (only the Write carries added lines)", len(turns))
	}
	if turns[0].ID != "u4" || turns[0].Ts.IsZero() {
		t.Fatalf("unexpected turn: %+v", turns[0])
	}
}

// TestParse_TooLongLineReturnsError pins the scanner contract: a record beyond
// the 32MB buffer surfaces an error instead of a silently truncated transcript.
func TestParse_TooLongLineReturnsError(t *testing.T) {
	huge := `{"type":"assistant","uuid":"u1","message":{"role":"assistant","content":[{"type":"text","text":"` +
		strings.Repeat("x", 33*1024*1024) + `"}]}}`
	if _, err := Parse(strings.NewReader(huge)); err == nil {
		t.Fatal("expected an error for a record larger than the scanner buffer")
	}
}

// failedEditTranscript is the v0.5.0 regression trigger: turn 1 is an Edit
// whose old_string is absent, so Claude Code rejects it with an is_error:true
// tool_result; turn 2 applies the real Edit that writes func fresh() {}.
const failedEditTranscript = `{"type":"assistant","timestamp":"2026-08-15T10:00:00Z","uuid":"u1","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_fail","name":"Edit","input":{"file_path":"main.go","old_string":"func missing() {}","new_string":"func fresh() {}"}}]}}
{"type":"user","timestamp":"2026-08-15T10:00:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_fail","is_error":true,"content":"Error: String to replace not found in file."}]}}
{"type":"assistant","timestamp":"2026-08-15T10:01:00Z","uuid":"u2","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_ok","name":"Edit","input":{"file_path":"main.go","old_string":"func keep() {}","new_string":"func keep() {}\n\nfunc fresh() {}"}}]}}
{"type":"user","timestamp":"2026-08-15T10:01:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_ok","is_error":false,"content":"ok"}]}}
`

// TestParse_SkipsFailedToolResultEdits is the v0.5.0 regression: a tool_use
// whose tool_result carries is_error:true was rejected and never changed the
// file, so it must not become a turn that can claim HEAD lines.
func TestParse_SkipsFailedToolResultEdits(t *testing.T) {
	turns, err := Parse(strings.NewReader(failedEditTranscript))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 {
		t.Fatalf("got %d turns want 1 (the rejected Edit must be dropped)", len(turns))
	}
	if turns[0].ID != "u2" || len(turns[0].Edits) != 1 {
		t.Fatalf("unexpected turn: %+v", turns[0])
	}
	ed := turns[0].Edits[0]
	if ed.Path != "main.go" || ed.Tool != "Edit" {
		t.Fatalf("unexpected edit: %+v", ed)
	}
	if want := []string{"", "func fresh() {}"}; !equalStrings(ed.AddedLines, want) {
		t.Fatalf("added=%q want %q", ed.AddedLines, want)
	}

	t.Run("successful tool_result is still scored", func(t *testing.T) {
		okTranscript := strings.Replace(failedEditTranscript, `"is_error":true`, `"is_error":false`, 1)
		turns, err := Parse(strings.NewReader(okTranscript))
		if err != nil {
			t.Fatal(err)
		}
		if len(turns) != 2 {
			t.Fatalf("got %d turns want 2 when the first Edit succeeded", len(turns))
		}
	})

	t.Run("transcript whose only Edit failed yields no turns", func(t *testing.T) {
		onlyFailed := strings.Join(strings.SplitN(failedEditTranscript, "\n", 3)[:2], "\n")
		turns, err := Parse(strings.NewReader(onlyFailed))
		if err != nil {
			t.Fatal(err)
		}
		if len(turns) != 0 {
			t.Fatalf("got %d turns want 0: %+v", len(turns), turns)
		}
	})
}

// TestParse_StripsLeadingBOM is the v0.5.0 regression: a UTF-8 BOM at the start
// of the transcript made json.Unmarshal reject the first record, silently
// dropping the first assistant Write turn.
func TestParse_StripsLeadingBOM(t *testing.T) {
	sample, err := os.ReadFile(filepath.Join("..", "..", "examples", "sample.jsonl"))
	if err != nil {
		t.Fatalf("read sample transcript: %v", err)
	}
	plain, err := Parse(bytes.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != 2 {
		t.Fatalf("BOM-less sample parsed %d turns want 2", len(plain))
	}

	bom := append([]byte{0xEF, 0xBB, 0xBF}, sample...)
	got, err := Parse(bytes.NewReader(bom))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("BOM-prefixed sample parsed %d turns want 2 (first record dropped)", len(got))
	}
	if !reflect.DeepEqual(got, plain) {
		t.Fatalf("BOM-prefixed sample differs from BOM-less parse:\n got=%+v\nwant=%+v", got, plain)
	}
}
