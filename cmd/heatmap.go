package cmd

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/SuperMarioYL/survmap/internal/render"
)

// NewHeatmapCmd builds the `survmap heatmap` subcommand: re-score the session
// and render a red/green survival heatmap. The default render is a plain
// colored terminal heatmap; --interactive wraps it in a tiny bubbletea viewer,
// and --html writes a standalone, shareable HTML heatmap.
func NewHeatmapCmd() *cobra.Command {
	var repoPath, htmlOut string
	var interactive bool
	cmd := &cobra.Command{
		Use:   "heatmap <session.jsonl>",
		Short: "Render a red/green survival heatmap",
		Long: `Heatmap re-scores the session and renders a red/green survival heatmap:
green turns produced lines that survived to HEAD, red turns were churn. The
terminal heatmap prints by default; --interactive runs a minimal bubbletea
viewer (quits on q/esc), and --html writes a standalone shareable HTML heatmap
(inline CSS, no external assets).`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runHeatmap(args[0], repoPath, htmlOut, interactive)
		},
	}
	cmd.Flags().StringVarP(&repoPath, "repo", "r", ".", "path to the git repo (worktree root)")
	cmd.Flags().BoolVar(&interactive, "interactive", false, "run a minimal bubbletea viewer (quits on q/esc)")
	cmd.Flags().StringVar(&htmlOut, "html", "", "write a standalone shareable HTML heatmap to this path")
	return cmd
}

func runHeatmap(sessionPath, repoPath, htmlOut string, interactive bool) error {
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
	if htmlOut != "" {
		html := render.RenderHTML(m, sessionPath)
		if err := writeFileAtomic(htmlOut, []byte(html)); err != nil {
			return fmt.Errorf("write html report: %w", err)
		}
		return nil
	}
	if interactive {
		return render.RunInteractiveHeatmap(m, sessionPath)
	}
	fmt.Print(render.RenderHeatmap(m, sessionPath))
	return nil
}

// writeFileAtomic writes data to a temp file in the destination directory and
// renames it over path, so a failed write leaves any previous report intact
// and never leaves a temp file behind.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".survmap-html-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}
