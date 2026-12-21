**English** | [简体中文](./README.md)

<p align="center">
  <a href="https://survmap.lei6393.com">Website</a> ·
  <a href="https://github.com/SuperMarioYL/survmap">GitHub</a> ·
  <a href="https://gitee.com/SuperMarioYL/survmap">Gitee mirror</a>
</p>

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/hero-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/hero-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/hero-dark.svg">
  <img src="./assets/presentation/hero-light.svg" width="960" alt="Survmap brand figure: session edits converging on HEAD survival">
</picture>

# survmap

**See which recorded edits remain in HEAD.**

Survmap parses a saved Claude Code session JSONL, extracts each assistant turn's file edits (Write, Edit, MultiEdit, NotebookEdit), and compares the substantive lines they added with the repository's current HEAD, scoring each turn as survived, churned, partial or skipped. The terminal table, red/green heatmap and shareable standalone HTML report all come from the same local attribution core — no model calls, and no upload of your transcript or code.

<p align="center">
  <a href="./LICENSE"><img src="https://img.shields.io/github/license/SuperMarioYL/survmap?color=5E5CE6&style=flat" alt="license"></a>
  <a href="https://github.com/SuperMarioYL/survmap/actions/workflows/ci.yml"><img src="https://img.shields.io/github/actions/workflow/status/SuperMarioYL/survmap/ci.yml?branch=main&label=ci&color=0071E3" alt="ci"></a>
  <a href="https://goreportcard.com/report/github.com/SuperMarioYL/survmap"><img src="https://goreportcard.com/badge/github.com/SuperMarioYL/survmap" alt="go report"></a>
  <img src="https://img.shields.io/badge/Go-1.24-00ADD8?logo=go&logoColor=white" alt="go">
  <a href="https://gitee.com/SuperMarioYL/survmap"><img src="https://img.shields.io/badge/Gitee-mirror-C71D23?logo=gitee&logoColor=white" alt="gitee mirror"></a>
</p>

## Why use it

After a long session, the final diff keeps only the result: you cannot tell which turns were kept and which were written, rolled back or rewritten (white-change). Once a session is finished, Survmap scores **whether each turn's edits are still in HEAD** and unfolds the replay into a per-turn report:

- **Per-turn attribution** — every score points back to a concrete turn and file line, not a single vague session total.
- **Content evidence** — each scored line records its HEAD path, line number and best-effort commit SHA; the survival verdict comes from git HEAD and is machine-checkable.
- **Fully local** — pure Go repo reads (go-git, no host git CLI), no model calls, no network.
- **Shareable output** — alongside the terminal red/green heatmap, `--html` exports a single-file report with inline CSS.

Survival is not value: a line may survive only because nobody touched it. Survmap reports a content-presence signal that is useful for locating turns worth reviewing, not for ranking developers.

## Architecture

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/architecture-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/architecture-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/architecture-dark.svg">
  <img src="./assets/presentation/architecture-light.svg" width="960" alt="Survmap architecture: session parser to attribution core to renderer">
</picture>

One single-file binary with three in-process modules and no microservices:

- **Session parser** (`internal/session`) — reads Claude Code JSONL, correlates `tool_use` with `tool_result`, and extracts each turn's file edits and added lines.
- **Attribution core** (`internal/attribution`) — matches added lines per file in order against HEAD, claiming each HEAD line at most once per session, then rolls verdicts up into survived / churned / partial / skipped.
- **Renderer** (`internal/render`) — per-turn table, red/green heatmap, minimal bubbletea viewer and standalone HTML report.

| Component | Responsibility |
| --- | --- |
| `Transcript edits` | internal/session |
| `HEAD content` | internal/git |
| `Ordered line matches` | internal/attribution |
| `Score / heatmap / HTML` | internal/render |

Counting rules:

- `Write` and `NotebookEdit` contribute their whole new content as added lines; `Edit` and `MultiEdit` count only the lines `new_string` truly introduces relative to `old_string`, so repeated context lines are not added content.
- Blank lines and bare braces are excluded from scoring; trailing whitespace is ignored in line comparison.
- Each HEAD line is claimed at most once per session, so identical content re-added by a later turn is never counted as survived twice.
- A rejected edit whose `tool_result` carries `is_error:true` is not a turn; no-op edits are skipped; a leading UTF-8 BOM on each line is stripped before parsing.
- Edit paths are canonicalized to repo-relative paths across absolute paths, relative spellings and symlinks; a file absent from HEAD scores as all churned, while git object read failures abort with an error.
- `--html` writes through a temp file in the destination directory and an atomic rename, so a failed write leaves the previous valid report intact.

## Install

Requires Go 1.24 (matching `go.mod`).

- **Download a binary** — grab the linux / darwin / windows amd64 / arm64 archives (zip for Windows) from [GitHub Releases](https://github.com/SuperMarioYL/survmap/releases) and verify with the matching `checksums.txt`.
- **go install** — `go install github.com/SuperMarioYL/survmap@latest`
- **Build from source** —

```bash
git clone https://github.com/SuperMarioYL/survmap.git
cd survmap
go build .
```

## Quickstart

The repository ships a two-turn synthetic edit example. Run the demo from the repository root first:

```bash
go run ./examples/presentation-demo
```

```text
turn-1: partial; survived=1 churned=1
turn-2: churned; survived=0 churned=1
total: 1/3 substantive lines present
```

Then run the real CLI on the same sample transcript; `examples/repo/` supplies the HEAD file, which you commit to a temporary repository before scoring:

```bash
go build .
rm -rf /tmp/survmap-demo && mkdir -p /tmp/survmap-demo
cp examples/repo/main.go examples/sample.jsonl /tmp/survmap-demo/
(cd /tmp/survmap-demo && git init -q && git add . && git -c user.name=demo -c user.email=demo@example.com commit -qm init)
./survmap score examples/sample.jsonl --repo /tmp/survmap-demo
./survmap heatmap examples/sample.jsonl --repo /tmp/survmap-demo
```

`score` prints the per-turn table and `heatmap` draws the same survival numbers as red/green bars:

<details>
<summary>Example output (the short HEAD SHA depends on your commit)</summary>

```text
$ ./survmap score examples/sample.jsonl --repo /tmp/survmap-demo
Survmap — survival attribution for examples/sample.jsonl against HEAD ab199da

TURN   FILE                                       TOOL         ADD  SURV  CHRN  STATUS
────────────────────────────────────────────────────────────────────────────────────────────────
1      main.go                                    Write          8     6     2  partial
2      main.go                                    Edit           2     0     2  churned
────────────────────────────────────────────────────────────────────────────────────────────────
Session: 2 turns · 6/10 lines survived (60.0%) · 1 wasted turns (50.0% of scored)
=> 40% of added lines were churn (1 of 2 turns all-churned).

$ ./survmap heatmap examples/sample.jsonl --repo /tmp/survmap-demo
Survival heatmap — examples/sample.jsonl vs HEAD ab199da

  1 ██████████████████░░░░░░    6/8    partial  main.go
  2 ░░░░░░░░░░░░░░░░░░░░░░░░    0/2    churned  main.go
════════════════════════════════════════════════════════════
6/10 lines survived (60.0%)  ·  40% churn
```

</details>

## Recorded demo

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/process-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/process-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/process-dark.svg">
  <img src="./assets/presentation/process-light.svg" width="960" alt="Survmap process figure: survived and churned verdicts across two turns">
</picture>

Every per-turn verdict comes from the demo command above: one of three supplied substantive lines remains, turn-1 is partial and turn-2 is churned.

```text
turn-1: partial; survived=1 churned=1
turn-2: churned; survived=0 churned=1
total: 1/3 substantive lines present
```

The complete command, output and scope note are recorded in [docs/demo-results.json](./docs/demo-results.json); inputs and reproduction code ship with the repository. `assets/demo.gif` is the repository's early terminal recording; [assets/demo.cast](./assets/demo.cast) records the current CLI's real output for the same example and can be replayed with `asciinema play assets/demo.cast`, while `docs/demo.tape` is the corresponding vhs recording script.

![Terminal demo](./assets/demo.gif)

## Usage

```bash
survmap score <session.jsonl> --repo /path/to/your/repo
survmap heatmap <session.jsonl> --repo /path/to/your/repo
survmap heatmap <session.jsonl> --repo /path/to/your/repo --interactive
survmap heatmap <session.jsonl> --repo /path/to/your/repo --html survival.html
```

Real Claude Code sessions usually live at `~/.claude/projects/<project>/<session>.jsonl`.

| Command / flag | What it does |
| --- | --- |
| `survmap score <session.jsonl>` | Prints the per-turn survived / churned / partial / skipped table and session summary (including churn percentage) |
| `survmap heatmap <session.jsonl>` | Prints the red/green survival heatmap and summary line |
| `survmap heatmap ... --interactive` | Opens the minimal bubbletea viewer in the terminal; quit with `q` / `esc` / `ctrl+c` |
| `survmap heatmap ... --html <path>` | Writes a standalone HTML report with inline CSS and no external assets; an existing target is replaced atomically |
| `-r, --repo <path>` | Repository worktree root, default `.` |
| `--version` / `--help` | Print the version or command help |

`score` only reads the repository and transcript and writes no files; `heatmap --html` writes only the report path you pass. Invalid arguments or git read failures exit non-zero.

## Configuration

- `--repo` / `-r` selects the repository root, default `.`; scoring reads only committed **HEAD** content, never uncommitted working-tree changes. Session edits need not be commits — Survmap only asks whether the lines this turn added are still present in the file at HEAD.
- One repository and one session per run; the `--html` report inlines all styles and loads no remote fonts, scripts or images.
- Matching runs per file in session order and consumes each line at most once per session; blank lines and bare braces are excluded, and trailing whitespace is ignored.
- The parser implements Claude Code's `tool_use` record shape (`Write` / `Edit` / `MultiEdit` / `NotebookEdit`); unparseable JSONL lines are skipped, and an over-long line (single line >32MB) returns an error.
- Blame evidence is a content-keyed best-effort walk (up to 1000 commits): it reports the originating commit for HEAD lines, but it is not a positional line diff; an unreadable HEAD object aborts scoring.

## Integrations and responsibilities

<picture>
  <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="./assets/presentation/integrations-mobile-dark.svg">
  <source media="(max-width: 600px)" srcset="./assets/presentation/integrations-mobile-light.svg">
  <source media="(prefers-color-scheme: dark)" srcset="./assets/presentation/integrations-dark.svg">
  <img src="./assets/presentation/integrations-light.svg" width="960" alt="Survmap inputs and outputs integration figure">
</picture>

The following routes are implemented in the source. Choose the input that matches your task and keep the generated report with your project:

| Route | Implemented role |
| --- | --- |
| Claude Code JSONL | Recorded file edit calls (Write / Edit / MultiEdit / NotebookEdit) |
| Git HEAD | Current committed file content and content-keyed blame evidence |
| Terminal view | Per-turn table, red/green heatmap and minimal interactive viewer |
| HTML | Standalone shareable report with inline CSS |
| Release archives | linux / darwin / windows × amd64 / arm64 with `checksums.txt` |

How this differs from `git blame`: `git blame` reports the last commit that touched each line; Survmap maps all lines added by each assistant turn to HEAD content presence and reports a turn-level survival ratio. Both use the same oracle (git HEAD), but at different granularity — Survmap's score is a content-matching signal, not a hard binding of a turn to a commit.

## Limits and roadmap

Known limits:

- Content survival is not a productivity or value measurement; similar lines can exist for unrelated reasons.
- The parser supports Claude Code's tool-use transcript shape; arbitrary Codex or other agent transcripts are not currently supported.
- The offline demo supplies explicit synthetic HEAD lines; it does not test a real repository history walk.
- Only committed HEAD is compared; working-tree changes are excluded, and each run covers one repository and one session.
- The blame commit attribution is a content-keyed best-effort result (up to 1000 commits), not a full `git blame`.

Roadmap (currently **not implemented** in this OSS release):

- [x] m1 — session parsing, HEAD attribution core and `survmap score`
- [x] m2 — red/green heatmap, minimal interactive viewer and `--html` standalone report
- [ ] m3 — Survmap Team ROI dashboard, optional local LLM natural-language summary and SRE GPU spend reconciliation hook
- [ ] Broader transcript adapters (for example Codex), cross-repo / monorepo attribution and richer rewrite-depth analysis

## Team edition (roadmap)

The open-source CLI is free forever on your machine, and your session logs and repository content never leave it. **Survmap Team** is the planned private paid surface: managed private deployment, a team ROI dashboard aggregating survival ratios by session / developer / repository, and SRE reconciliation reports that translate churned turns into private GPU ¥/accelerator-hour. It is not a cloud SaaS that uploads your data; the current repository does not include these team features.

## FAQ

**Which git does survmap measure? What about uncommitted files changed during the session?**

The oracle is the current HEAD of the repository passed to `--repo`. Session edits need not be commits; Survmap only checks whether the lines a turn added still exist in HEAD's files. Uncommitted working-tree changes are not scored — HEAD is the machine-checkable anchor.

**How is survival attribution different from git blame?**

`git blame` reports the last commit for each line; Survmap maps all lines added by each agent turn to HEAD survival/churn and reports a turn-level ratio rather than line-level blame. Turns are not commits, so this is content-presence matching (a high-suggestiveness indicator), not a hard binding of turns to commits.

**What happens to Survmap if Claude Code ships native per-turn survival scoring?**

Survmap's oracle is git HEAD and does not depend on a platform's self-reported score; a locally reproducible report that preserves evidence still has value for offline review and cross-tool sessions. The current implementation explicitly targets Claude Code's transcript shape; other transcripts need their own adapters.

**Do my session logs or code leave my machine?**

No. Scoring runs entirely on your host, calls no model and makes no network request; only `heatmap --html` writes a report at the path you choose. The planned team edition is privately deployed too, not a cloud SaaS.

## License and contributions

MIT License, see [LICENSE](./LICENSE). Issues and PRs are welcome; when reporting a problem, include a minimal input, the command you ran and the observed output.

<p align="center"><sub>MIT License · independently maintained</sub></p>
