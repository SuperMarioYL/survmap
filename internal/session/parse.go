// Package session parses coding-agent session transcripts (JSONL) into turns.
//
// m1 supports the Claude Code transcript format stored under
// ~/.claude/projects/<project>/<session>.jsonl. Each line is one JSON record;
// assistant records carry tool_use blocks (Write / Edit / MultiEdit /
// NotebookEdit) that mutate files. We turn each assistant record into one Turn
// holding the file edits it performed.
package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

// FileEdit captures one file-mutating tool call within a turn.
type FileEdit struct {
	// Path is the file path exactly as recorded in the transcript (absolute or
	// repo-relative). The caller normalizes it against the repo root.
	Path string
	// Tool is the originating tool name: Write, Edit, MultiEdit, NotebookEdit.
	Tool string
	// AddedLines holds the content of lines introduced by this edit. For Edit and
	// MultiEdit only lines absent from the replaced old_string count; Write and
	// NotebookEdit carry their whole new content because the transcript holds no
	// prior text for them. The attribution core matches these against the file's
	// lines at HEAD.
	AddedLines []string
	// LinesAdded is len(AddedLines).
	LinesAdded int
	// LinesRemoved is the number of lines the edit removed, when knowable
	// (Edit/MultiEdit); 0 for Write.
	LinesRemoved int
}

// Turn is one assistant response, possibly containing several file edits.
type Turn struct {
	ID    string
	Ts    time.Time
	Edits []FileEdit
}

// Parse reads a Claude Code session transcript (JSONL) and returns the
// assistant turns with their file edits, in order. Lines that fail to unmarshal
// are skipped (the transcript interleaves tool results and system records).
// The records are read before the turns are built so a tool_result with
// is_error:true can exclude the rejected tool_use it belongs to; a rejected
// edit never touched the file and must not claim HEAD lines. A leading UTF-8
// BOM on any line is stripped before decoding.
func Parse(r io.Reader) ([]Turn, error) {
	scanner := bufio.NewScanner(r)
	// Sessions can embed large file contents on a single line.
	scanner.Buffer(make([]byte, 0, 64*1024), 32*1024*1024)

	var entries []transcriptEntry
	for scanner.Scan() {
		line := strings.TrimPrefix(scanner.Text(), "\ufeff")
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var ent transcriptEntry
		if err := json.Unmarshal([]byte(line), &ent); err != nil {
			// Not a structured record we care about (e.g. a raw tool result).
			continue
		}
		if ent.Type == "assistant" || ent.Type == "user" {
			entries = append(entries, ent)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan transcript: %w", err)
	}

	failed := failedToolUses(entries)
	var turns []Turn
	turnIdx := 0
	for _, ent := range entries {
		if ent.Type != "assistant" {
			continue
		}
		t, ok := parseAssistant(ent, failed)
		if !ok || len(t.Edits) == 0 {
			// Assistant turn with no file edits carries no survival signal.
			continue
		}
		turnIdx++
		if t.ID == "" {
			t.ID = fmt.Sprintf("turn-%d", turnIdx)
		}
		turns = append(turns, t)
	}
	return turns, nil
}

// failedToolUses returns the tool_use ids whose matching tool_result record
// reports is_error:true. A rejected Edit (for example old_string not found)
// still appears as a normal assistant tool_use block; only the user record
// carrying its tool_result says the edit was not applied.
func failedToolUses(entries []transcriptEntry) map[string]bool {
	failed := make(map[string]bool)
	for _, ent := range entries {
		if ent.Type != "user" || len(ent.Message) == 0 {
			continue
		}
		var msg message
		if err := json.Unmarshal(ent.Message, &msg); err != nil {
			continue
		}
		var blocks []block
		if err := json.Unmarshal(msg.Content, &blocks); err != nil {
			// String content carries no tool_result blocks.
			continue
		}
		for _, b := range blocks {
			if b.Type == "tool_result" && b.IsError && b.ToolUseID != "" {
				failed[b.ToolUseID] = true
			}
		}
	}
	return failed
}

// --- transcript schema (the subset we read) ---

type transcriptEntry struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	UUID      string          `json:"uuid"`
	Message   json.RawMessage `json:"message"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"` // string or []block
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`          // tool_use id
	ToolUseID string          `json:"tool_use_id"` // tool_result target
	IsError   bool            `json:"is_error"`    // tool_result error flag
	Name      string          `json:"name"`        // tool_use name
	Text      string          `json:"text"`        // text block
	Input     json.RawMessage `json:"input"`       // tool_use input
}

type writeInput struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}

type editInput struct {
	FilePath  string `json:"file_path"`
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

type multiEditInput struct {
	FilePath string     `json:"file_path"`
	Edits    []editPart `json:"edits"`
}

type editPart struct {
	OldString string `json:"old_string"`
	NewString string `json:"new_string"`
}

// NotebookEdit input: cell replacement, "added" = new_source lines.
type notebookInput struct {
	NotebookPath string `json:"notebook_path"`
	NewSource    string `json:"new_source"`
	CellNumber   int    `json:"cell_number"`
}

func parseAssistant(ent transcriptEntry, failed map[string]bool) (Turn, bool) {
	var msg message
	if len(ent.Message) == 0 {
		return Turn{}, false
	}
	if err := json.Unmarshal(ent.Message, &msg); err != nil {
		return Turn{}, false
	}
	if msg.Role != "assistant" {
		return Turn{}, false
	}

	var blocks []block
	// content may be a plain string (text-only response) or an array of blocks.
	if err := json.Unmarshal(msg.Content, &blocks); err != nil {
		// String content => no tool_use, nothing to attribute.
		return Turn{}, false
	}

	t := Turn{}
	if ent.UUID != "" {
		t.ID = ent.UUID
	}
	if ent.Timestamp != "" {
		// Best-effort; a bad timestamp never aborts parsing.
		if ts, err := time.Parse(time.RFC3339, ent.Timestamp); err == nil {
			t.Ts = ts
		}
	}

	for _, b := range blocks {
		if b.Type != "tool_use" {
			continue
		}
		if b.ID != "" && failed[b.ID] {
			// The tool_result reported an error: this edit was rejected and
			// never changed the file.
			continue
		}
		fe, ok := parseEdit(b.Name, b.Input)
		if !ok || fe.LinesAdded == 0 {
			continue
		}
		t.Edits = append(t.Edits, fe)
	}
	return t, len(t.Edits) > 0
}

func parseEdit(name string, raw json.RawMessage) (FileEdit, bool) {
	fe := FileEdit{Tool: name}
	switch name {
	case "Write":
		var in writeInput
		if err := json.Unmarshal(raw, &in); err != nil || in.FilePath == "" {
			return fe, false
		}
		fe.Path = in.FilePath
		fe.AddedLines = splitLines(in.Content)
		fe.LinesAdded = len(fe.AddedLines)
	case "Edit":
		var in editInput
		if err := json.Unmarshal(raw, &in); err != nil || in.FilePath == "" {
			return fe, false
		}
		if in.NewString == in.OldString {
			return fe, false // no-op edit
		}
		fe.Path = in.FilePath
		var removed []string
		fe.AddedLines, removed = introducedLines(in.OldString, in.NewString)
		fe.LinesAdded = len(fe.AddedLines)
		fe.LinesRemoved = len(removed)
	case "MultiEdit":
		var in multiEditInput
		if err := json.Unmarshal(raw, &in); err != nil || in.FilePath == "" {
			return fe, false
		}
		fe.Path = in.FilePath
		for _, e := range in.Edits {
			if e.NewString == e.OldString {
				continue
			}
			added, removed := introducedLines(e.OldString, e.NewString)
			fe.AddedLines = append(fe.AddedLines, added...)
			fe.LinesRemoved += len(removed)
		}
		fe.LinesAdded = len(fe.AddedLines)
	case "NotebookEdit":
		var in notebookInput
		if err := json.Unmarshal(raw, &in); err != nil || in.NotebookPath == "" {
			return fe, false
		}
		fe.Path = in.NotebookPath
		fe.AddedLines = splitLines(in.NewSource)
		fe.LinesAdded = len(fe.AddedLines)
	default:
		return fe, false
	}
	return fe, fe.LinesAdded > 0
}

// introducedLines splits an Edit's old/new text into the lines the edit actually
// introduced and removed. Claude Code records the whole replacement text, so
// new_string normally repeats unchanged surrounding lines as context; counting
// those as added content inflates the survival ratio and, because the scorer
// claims each HEAD line once per session, turns the next turn's context copies
// into phantom churn. A line present on both sides is unchanged even when it
// moved, so it is neither added nor removed. Lines are compared with trailing
// whitespace trimmed — the same normalization the scorer applies to HEAD lines
// (internal/attribution lineEq), so a trailing-space copy is not "new" content.
func introducedLines(oldText, newText string) (added, removed []string) {
	oldLines := splitLines(oldText)
	newLines := splitLines(newText)
	oldRemaining := countByContent(oldLines)
	newRemaining := countByContent(newLines)
	for _, ln := range newLines {
		k := trimRightSpace(ln)
		if oldRemaining[k] > 0 {
			oldRemaining[k]--
			continue
		}
		added = append(added, ln)
	}
	for _, ln := range oldLines {
		k := trimRightSpace(ln)
		if newRemaining[k] > 0 {
			newRemaining[k]--
			continue
		}
		removed = append(removed, ln)
	}
	return added, removed
}

func countByContent(lines []string) map[string]int {
	counts := make(map[string]int, len(lines))
	for _, ln := range lines {
		counts[trimRightSpace(ln)]++
	}
	return counts
}

func trimRightSpace(s string) string {
	return strings.TrimRight(s, " \t\r")
}

// splitLines splits content on newlines, dropping a single trailing empty line
// produced by a terminating newline. Empty content yields no lines.
func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" && strings.HasSuffix(content, "\n") {
		lines = lines[:n-1]
	}
	return lines
}
