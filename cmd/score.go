// Package cmd wires Survmap's cobra subcommands.
package cmd

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/survmap/internal/attribution"
	"github.com/SuperMarioYL/survmap/internal/git"
	"github.com/SuperMarioYL/survmap/internal/render"
	"github.com/SuperMarioYL/survmap/internal/session"
)

// NewScoreCmd builds the `survmap score` subcommand: parse a Claude Code
// session transcript, blame each touched file at the repo's HEAD, and print a
// per-turn survival table.
func NewScoreCmd() *cobra.Command {
	var repoPath string
	cmd := &cobra.Command{
		Use:   "score <session.jsonl>",
		Short: "Score each turn's added lines against HEAD survival",
		Long: `Score parses a Claude Code session transcript (JSONL), extracts every
assistant turn's file edits, blames each touched file at the repo's current
HEAD, and prints a per-turn table of survived vs churned lines. The oracle is
git HEAD; the session log and the repo never leave the host.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runScore(args[0], repoPath)
		},
	}
	cmd.Flags().StringVarP(&repoPath, "repo", "r", ".", "path to the git repo (worktree root)")
	return cmd
}

func runScore(sessionPath, repoPath string) error {
	turns, err := loadTurns(sessionPath)
	if err != nil {
		return err
	}
	repoRoot := absRepo(repoPath)
	turns = normalizePaths(repoRoot, turns)

	m, _, err := openAndScore(turns, repoRoot)
	if err != nil {
		return err
	}
	fmt.Print(render.RenderScoreTable(m, sessionPath))
	return nil
}

// absRepo returns the absolute path to the repo worktree root.
func absRepo(repoPath string) string {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		return repoPath
	}
	return abs
}

// openAndScore opens the repo, scores the turns against HEAD, and returns the
// survival map plus the opened repo (for callers that want the HEAD sha).
func openAndScore(turns []session.Turn, repoRoot string) (attribution.SessionSurvivalMap, *git.Repo, error) {
	repo, err := git.Open(repoRoot)
	if err != nil {
		return attribution.SessionSurvivalMap{}, nil, err
	}
	m, err := attribution.Score(turns, repo)
	if err != nil {
		return attribution.SessionSurvivalMap{}, nil, err
	}
	return m, repo, nil
}

// loadTurns opens and parses a session transcript.
func loadTurns(sessionPath string) ([]session.Turn, error) {
	f, err := os.Open(sessionPath)
	if err != nil {
		return nil, fmt.Errorf("open session: %w", err)
	}
	defer f.Close()
	turns, err := session.Parse(f)
	if err != nil {
		return nil, fmt.Errorf("parse session: %w", err)
	}
	if len(turns) == 0 {
		return nil, fmt.Errorf("no assistant turns with file edits found in %s", sessionPath)
	}
	return turns, nil
}

// normalizePaths converts every edit's file path to a canonical repo-relative,
// forward-slash path so it can be looked up in the HEAD tree. Symlinks are
// resolved on both the repo root and absolute edit paths before relativizing,
// so a repo reached through a symlinked parent and an edit recorded through a
// different spelling share one canonical path. Deleted files resolve through
// their deepest existing ancestor, and already-relative paths are canonicalized
// with path.Clean so spelling variants ("./main.go", "sub/../main.go") resolve
// exactly like "main.go" — both for the HEAD tree lookup and for the
// session-wide per-file claim set.
func normalizePaths(repoRoot string, turns []session.Turn) []session.Turn {
	root := resolveSymlinks(repoRoot)
	for ti := range turns {
		for ei := range turns[ti].Edits {
			turns[ti].Edits[ei].Path = canonicalEditPath(root, turns[ti].Edits[ei].Path)
		}
	}
	return turns
}

func canonicalEditPath(root, p string) string {
	if filepath.IsAbs(p) {
		resolved := resolveSymlinks(p)
		if rel, err := filepath.Rel(root, resolved); err == nil && !isOutsideRepo(rel) {
			p = rel
		}
	}
	return path.Clean(filepath.ToSlash(p))
}

// resolveSymlinks resolves symlinks along p. When p itself does not exist (for
// example an edit to a file deleted before scoring), it resolves the deepest
// existing ancestor and rejoins the remaining components. On error it falls
// back to the original path.
func resolveSymlinks(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(resolveSymlinks(parent), filepath.Base(p))
}

// isOutsideRepo reports whether a filepath.Rel result escapes the repo root.
// Both ".." and "../..." escape, while a legitimate name such as "..foo" does
// not.
func isOutsideRepo(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
