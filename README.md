<div align="center">

<img src="assets/banner.svg" alt="gitsize-guard — Stop AI agents from bloating your Git repo." width="1280">

[![MIT license](https://img.shields.io/badge/license-MIT-52cbd5)](LICENSE)
[![Latest tag](https://img.shields.io/github/v/tag/ratuhin1122/gitsize-guard?label=release)](https://github.com/ratuhin1122/gitsize-guard/releases)
[![Go 1.22+](https://img.shields.io/badge/Go-1.22%2B-00ADD8)](https://go.dev/doc/install)
[![Claude Code plugin](https://img.shields.io/badge/Claude_Code-plugin-a78bfa)](.claude-plugin/plugin.json)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-52cbd5)](CONTRIBUTING.md)
[![Open issues](https://img.shields.io/github/issues/ratuhin1122/gitsize-guard)](https://github.com/ratuhin1122/gitsize-guard/issues)

A Claude Code plugin that checks repository growth before `Write`, `git add`, and `git commit` run.

[Install](#install) · [How it works](#how-it-works) · [Privacy and security](#privacy-and-security) · [Configuration](#configuration) · [Limitations](#limitations) · [Contributing](#contributing)

</div>

## The problem

AI agents create and commit files faster than a person can review each change.
A model file, video, or generated artifact can enter Git history in seconds.
Deleting it later leaves the original blob in history unless that history is rewritten. GitHub also blocks individual files larger than 100 MiB.
gitsize-guard adds a size check to Claude Code's tool flow before those additions are staged or committed.

## Demo

![gitsize-guard blocking a 150 MB commit, then gitsize history showing what made the repository grow](assets/demo-v0.5.0.gif)

A recorded Claude Code session (2.1.355, Sonnet 5.6) with gitsize-guard 0.5.0 loaded via `--plugin-dir`, in a sample repository with backdated commits:

1. **Block a large commit.** Asked to commit a 150 MB `model.bin`, Claude set up Git LFS and staged the file in one command. The hook denied it before it ran, because it can't see an LFS rule that the same command is about to add. Claude then set up LFS as its own step, and the commit stored only a small pointer in Git.
2. **Find what made the repository grow.** Claude ran [`gitsize history`](#repository-growth-history). It showed that 22.9 MB of the 32.2 MB total came from `data/samples.parquet`, a dataset that was deleted the next day but is still in the history.

The animation replays the session's `stream-json` logs. Commands, hook output and replies come from the logs, except that long lines are wrapped, long output and replies are shortened (marked `…`), and colors and pauses are added. The session ran headless (`claude -p`, resumed for the second prompt), so the interactive TUI is not shown. The `gitsize` binary was built from source and added to `PATH`.

<details>
<summary>Try the demo or check a threshold locally</summary>

Run [scripts/demo-setup.sh](scripts/demo-setup.sh). It creates an isolated repository with a baseline commit and settings that register this checkout's hook. Open Claude Code in the directory it prints, then ask it to create a 150 MB dummy file and commit it. The expected result is a denial; a compound creation-and-commit command must first be split into separate commands. **This workflow has not been verified in a live Claude Code session.**

For a CLI check, build the binary as shown below, then use a scratch repository:

```bash
GUARD="$PWD"
cd "$(mktemp -d)" && git init -q
"$GUARD/scripts/make-large-file.sh" 150 test_model.bin
"$GUARD/bin/gitsize" analyze --file test_model.bin
```

You can also send a simulated PreToolUse JSON payload to [hooks/pretooluse-gitsize.sh](hooks/pretooluse-gitsize.sh), with `tool_name: "Bash"`, `tool_input.command: "git add test_model.bin"`, and `cwd` set to the scratch repository's absolute path.

</details>

## Features

- Blocks oversized `Write` payloads and `git add` / `git commit` operations.
- Detects exact content reuse against `HEAD` so eligible duplicate blobs add zero measured growth.
- Warns about near-duplicates of another HEAD path (**v0.3.0**, advisory only).
- Flags likely generated files and dependency trees (**v0.4.0**, advisory only), with confidence tiers and allowlists.
- Measures Git LFS pointers without executing the LFS filter.
- Never writes objects or refreshes the index in your repository's `.git` directory.
- Uses deterministic measurements and chunking; no AI participates in measuring content. Time budgets can affect whether an advisory completes.

<details>
<summary>Supported command forms</summary>

Static parsing handles file paths, directories, globs, `git add .`, `-A`, `-u`, `--renormalize`, `git commit`, `-a`, and commit paths. It also recognizes `git -C`, `--work-tree` with its own `.git`, Git aliases, `cd dir && ...`, and `cd "$(git rev-parse --show-toplevel)"`.

Inline shell forms include `sh -c`, `bash` heredocs, and Claude Code's `git commit -m "$(cat <<'EOF' ... EOF)"` pattern. Ambiguous selections are estimated and surfaced through an `ask`; parsing is best-effort.

</details>

## Install

Add the marketplace, then install the plugin:

```text
/plugin marketplace add ratuhin1122/gitsize-guard
/plugin install gitsize-guard@gitsize-guard-marketplace
```

**Requirements:** Git, plus either Go **1.22+** or a [prebuilt binary](#prebuilt-binaries-no-go-needed). **Windows requires Git Bash.** gitsize-guard works with projects in any language; Go is only used to build the tool itself.

### Prebuilt binaries (no Go needed)

1. Install the plugin as above, then download the archive for your system from the [v0.5.0 release](https://github.com/ratuhin1122/gitsize-guard/releases/tag/v0.5.0): `windows`, `linux` or `darwin` (macOS), with `amd64` (Intel/AMD) or `arm64` (including Apple silicon).
2. Check it against `SHA256SUMS` from the same release: `sha256sum <archive>`, or `shasum -a 256 <archive>` on macOS.
3. Extract it to a folder you control, outside your projects.
4. Set `GITSIZE_BIN` to the full path of the extracted `gitsize` (`gitsize.exe` on Windows), or add its folder to `PATH`. Then restart Claude Code.

If Go is installed too, `GITSIZE_BIN` takes priority over the plugin's own build, and the plugin's own build takes priority over `PATH`. A plugin update does not update a downloaded binary, so download the matching release again.

The binaries are not code-signed, so Windows SmartScreen or macOS Gatekeeper may warn about them. If you prefer not to run them, let the plugin build from source.

**Partial clones:** in a partial clone (one with a promisor remote, such as `git clone --filter=blob:none`), near-duplicate discovery is skipped with a note, because listing and reading HEAD's missing blobs makes git fetch them, even with `GIT_NO_LAZY_FETCH=1`. Tested with **git 2.44.0.windows.1**: with default settings, a `blob:none` clone traced 0 fetches under `GIT_TRACE` for new files, a near-duplicate copy, and a modified tracked file whose HEAD blob is missing (`TestHookPartialCloneDoesNotFetch`). Without the skip, the same test fetched every missing blob. Other git versions have not been tested.

Without a prebuilt binary, the first hook call builds one offline (`GOPROXY=off`, `GOTOOLCHAIN=local`) into `${CLAUDE_PLUGIN_DATA}`. Source changes trigger a rebuild. This repository contains both the [plugin](.claude-plugin/plugin.json) and its [marketplace](.claude-plugin/marketplace.json), with [hook registration](hooks/hooks.json).

<details>
<summary>Local checkout and manual installation</summary>

To load a checkout through the plugin manager:

```bash
claude --plugin-dir /absolute/path/to/gitsize-guard
```

Alternatively, register the script **from your trusted gitsize-guard checkout** in `~/.claude/settings.json` or a project's `.claude/settings.json`. Do not copy the script into other repositories.

```json
{
  "hooks": {
    "PreToolUse": [{
      "matcher": "Bash|PowerShell|Write",
      "hooks": [{
        "type": "command",
        "command": "\"/absolute/path/to/gitsize-guard/hooks/pretooluse-gitsize.sh\"",
        "shell": "bash",
        "timeout": 30
      }]
    }]
  }
}
```

Merge this entry into an existing `PreToolUse` array; do not overwrite other hooks. Keep the escaped quotes around paths containing spaces, or the hook may silently fail. `"shell": "bash"` selects Git Bash on Windows instead of resolving a WSL `bash.exe` from `PATH`.

The checkout's own [.claude/settings.json](.claude/settings.json) uses `$CLAUDE_PROJECT_DIR`. Start a new Claude Code session after changing hook settings.

</details>

## How it works

```text
Claude Code Bash / Write call
             |
        PreToolUse hook
             |
          Go CLI ---> Git: paths, sizes, HEAD blobs
             |
      measure + assess risk
             |
  deny / ask / normal permission flow
```

Growth means **uncompressed new blob bytes**, counted per repository; it is not a prediction of packed disk usage. Git LFS content counts as its pointer. Other filters and working-tree encodings are measured in a temporary object directory outside the repository.

| Situation | Decision |
| --- | --- |
| Exact growth reaches 100 MB (default) | `deny` |
| Exact growth reaches 50 MB (default) | `ask` |
| Estimated growth reaches a threshold | `ask` |
| Near-duplicate found while size risk is low | `ask`; growth stays unchanged |
| Strong generated-file match (or strict weak match) while size risk is low | `ask`; growth stays unchanged |
| Files/index change before staging or committing in the same command | `deny`; run the Git step separately |
| Unresolved repository or Git analysis error | Usually `ask`; see failure modes below |
| No actionable risk | No output; normal Claude Code permissions apply |

The hook **never emits `allow`**. Reasons accompany `deny` and `ask` decisions, including near-duplicate and generated-file advice. Gitignored `Write` targets are skipped.

<details>
<summary>Measurement details, CLI, and security model</summary>

Plain files under 1 MiB count at face value without hashing. Larger files are hashed to detect reuse in `HEAD`; after 1 GiB of hashing per check, remaining files count at face value. Non-LFS filters run for up to 64 files of at least 1 MiB per check; remaining filtered files count at working-tree size. Your filter commands can still have their own side effects.

A command such as `dd ... && git add model.bin && git commit`, or `git stash pop && git commit`, changes files or the index before the guard can measure them. It is denied with instructions to run the Git step separately. Branch creation (`git checkout -b`), tests, and checksums do not count as those mutations.

Build and inspect JSON reports directly:

```bash
go build -o bin/gitsize ./cmd/gitsize
./bin/gitsize analyze --file model.bin --file assets/video.mp4
./bin/gitsize analyze --staged
./bin/gitsize analyze --pending --failure-mb 200
```

File paths are relative to the current directory. `--staged` checks what a commit would record; `--pending` checks pending additions. `analyze` exits `0` for low/medium risk, `1` for high risk, and `2` for errors. `gitsize hook` is the PreToolUse entry point; its protocol uses exit `0` with a decision or empty output.

The shim runs binaries only from an absolute `GITSIZE_BIN`, its trusted source build, or an absolute `PATH` entry. Relative `PATH` entries are removed before resolving tools. Keep your own `PATH` entries absolute.

Source builds are cached per checkout and isolated from `GOOS`, `GOARCH`, `GOFLAGS`, `go.work`, saved `go env -w` settings, and VCS stamping. Every Git call sets `GIT_NO_LAZY_FETCH=1` and `GIT_OPTIONAL_LOCKS=0`; the analyzer avoids object writes and index refreshes in the repository.

</details>

## Privacy and security

gitsize-guard runs on your computer. It has no network code, telemetry or account, and sends no data to the author.

**When it runs:** before each Claude Code `Bash`, `PowerShell` and `Write` call, through one [hook script](hooks/pretooluse-gitsize.sh). `gitsize analyze` and `gitsize history` run only when you or Claude call them.

**What it reads**

- The hook input from Claude Code: the command, or the file path and content for `Write`, and the working directory.
- Sizes and content of files about to be added, and Git data such as paths, blob sizes and `HEAD` content used for comparison.
- Its own `GITSIZE_*` settings and an optional `.gitsizeallow` file. It does not look for API keys, tokens or passwords.

**What it runs:** your installed `git` and standard shell tools, and `go build` if it needs to build itself. The build is offline (`GOPROXY=off`). Git filters you have configured (other than LFS) may also run while files are measured, and those commands are yours: they can do anything you set them up to do.

**What it writes:** its own build in Claude Code's plugin data folder (or `~/.cache/gitsize-guard`), Go's build cache, and a temporary folder that is removed after each check (if a check is interrupted, a later one removes it). It does not write to your repository or its `.git` folder.

**What Claude sees:** the reason for a `deny` or `ask`, which can include file names and sizes, becomes part of your Claude Code session. So does the output of any `gitsize` command Claude runs.

**What it is not:** a security boundary. It catches accidental repository growth, not someone deliberately avoiding it. See [Limitations](#limitations).

To report a problem, [open an issue](https://github.com/ratuhin1122/gitsize-guard/issues). Leave out private paths and file contents.

## Configuration

Defaults: **50 MB warning**, **100 MB block**, and near-duplicate detection enabled at **90% similarity** for files of **5 MiB or more**. Size options named `MB` use 1,048,576 bytes (MiB).

Set environment variables **before launching Claude Code**. Commands run by Claude cannot change the hook's parent environment. Explicit flags override the corresponding environment variable independently; the threshold, near-duplicate, and generated-file flags work with both `analyze` and `hook`.

<details>
<summary>All configuration flags and environment variables</summary>

| CLI flag | Environment variable | Default | Meaning / accepted values |
| --- | --- | --- | --- |
| `--warning-mb` | `GITSIZE_WARNING_MB` | `50` | Growth that triggers confirmation |
| `--failure-mb` | `GITSIZE_FAILURE_MB` | `100` | Exact growth that triggers denial |
| `--near-dup=<bool>` | `GITSIZE_NEARDUP` | `true` / `1` | Flag: `true` / `false`; env: `0` / `1` |
| `--near-dup-threshold` | `GITSIZE_NEARDUP_THRESHOLD` | `0.90` | Finite number from `0.5` to `1.0` |
| `--near-dup-min-mb` | `GITSIZE_NEARDUP_MIN_MB` | `5` | Whole MiB, `1`–`1048576` |
| `--generated=<bool>` | `GITSIZE_GENERATED` | `true` / `1` | Flag: `true` / `false`; env: `0` / `1` |
| `--generated-allow <glob>` | `GITSIZE_GENERATED_ALLOW` | `.gitsizeallow`, if present | Repeat the flag; separate env globs with commas |
| `--generated-strict-weak=<bool>` | `GITSIZE_GENERATED_STRICT_WEAK` | `false` / `0` | Ask on weak evidence; env: `0` / `1` |
| — | `GITSIZE_BIN` | — | Absolute path to a trusted executable instead of building. It must be something Git Bash can run: a binary (`gitsize.exe` on Windows) or a script with a `#!` line. Windows `.cmd`/`.bat` files are not executable in Git Bash and are ignored; the shim then falls back to its own build |

Setting only one size threshold moves the other to meet it if necessary: `GITSIZE_FAILURE_MB=40` alone lowers the warning to 40 MB.

A threshold of **0** is valid and taken literally: `GITSIZE_WARNING_MB=0` asks before any staging that adds at least one byte, and `GITSIZE_FAILURE_MB=0` (which also lowers the warning to 0) denies it. Commands that add nothing, such as committing with nothing staged, stay silent. No configuration error is reported for 0.

Invalid settings make `analyze` return an error. The hook keeps valid settings, substitutes defaults for invalid ones, and surfaces configuration errors through an `ask` on staging or `Write` calls. An existing `deny` stays a `deny`.

```bash
gitsize analyze --pending --near-dup-threshold 0.95 --near-dup-min-mb 12
gitsize analyze --pending --near-dup=false
```

</details>

## Near-duplicate detection

The analyzer compares large working-tree files, staged blobs, and `Write` content with **another path in HEAD**. Deterministic content-defined chunks recognize shared content even after insertions. Similarity is the fraction of new-file bytes covered by matching chunks, respecting the multiplicity of old chunks. Updating the same HEAD path does not count as adding a duplicate.

This is **advisory only**: it never reduces `growth_bytes`, lowers risk, or raises risk to high. A match raises low risk to medium, causing an `ask`; medium and high risk retain their level. The reason recommends replacing the existing file rather than adding a copy, or tracking versions with Git LFS / external storage.

<details>
<summary>Candidates, budgets, and JSON output</summary>

At most five HEAD candidates are compared, with sizes from half to twice the new file's size, ordered by size proximity and then path. Git LFS pointers are skipped. Checks share a **512 MiB read budget** and a **5-second production deadline**. Budget limits and unavailable local blobs cause skips with human-readable `notes` in the CLI report, rather than analysis failure.

Matches add per-file `near_duplicate` metadata (`path`, `similarity`, `shared_bytes`, `candidate_size`) and a report-level `near_duplicates` count. Reasons include sentences such as “copy.bin is ~94% identical to original.bin already in HEAD”.

</details>

## Generated-file awareness

Enabled by default in **v0.4.0**, this advisory detects likely dependency trees, caches, build output, coverage reports, compiled/minified files, source maps, logs, OS metadata, and generated-code headers. It checks selected working-tree files, staged blobs, and `Write` content; content inspection reads only the first **2048 bytes**. It groups findings by category into a count and total file size, rather than emitting one reason per file.

| Confidence | Default behavior |
| --- | --- |
| **Strong** | Raises low risk to medium so the hook asks for confirmation. |
| **Weak** | Adds a CLI report note without changing risk. `--generated-strict-weak` requests the same confirmation as strong evidence; JSON confidence remains `weak`. |

**By default, weak matches alone appear in CLI output only; the hook stays silent.** This includes a new `dist/` folder. Enable `--generated-strict-weak` to request confirmation for weak matches. Weak notes may also accompany an `ask` or `deny` already triggered by another finding.

Files whose paths already exist in **HEAD** are skipped entirely, including modified files and generated-code headers. Staged renames detected by Git from a tracked HEAD path are also skipped; copying a tracked file to a new path is still a new file.

A matching folder already represented by files in **HEAD** is suppressed, with no generated-file annotation or note. Merely staging a folder does not count as intentional HEAD content. Files ignored by Git but being added anyway (for example, with `git add -f`) provide strong evidence, subject to the same allowlist and HEAD suppression rules.

Generated-file advice **never changes `growth_bytes`, lowers risk, or raises risk above medium**. Existing size-based denials still apply. Recommendations include adding the folder to `.gitignore`, running `git rm -r --cached <folder>` if already staged, or storing build output in release assets or CI artifacts. The guard does not run those fixes for you.

<details>
<summary>Detection rules</summary>

- **Strong path segments:** `node_modules`, `__pycache__`, `.next`, `.nuxt`, `.gradle`, `.pytest_cache`, `.mypy_cache`, `.nyc_output`, `htmlcov`, `.terraform`.
- **Strong filenames:** `*.pyc`, `*.pyo`, `*.class`, `.DS_Store`, `Thumbs.db`.
- **Weak filenames:** `*.log`, `*.map`, `*.min.js`, `*.min.css`, `*.exe`, `*.dll`, `*.so`, `*.dylib`, `*.o`, `*.obj`. These can be intentional distributions or retained evidence.
- **Weak directory segments:** `dist`, `build`, `out`, `target`, `vendor`, `bin`, `obj`, `.cache`, `coverage`. Names such as `rebuild` and `builder.go` do not match.
- **Strong content markers:** `Code generated` together with `DO NOT EDIT` on one line, `@generated`, `This file was automatically generated`, or `auto-generated by`. The last two are case-insensitive. A marker counts only in the **first 5 lines**, at the **start of a comment line** (after `//`, `/*`, `*`, `#`, `--`, `;`, `<!--`, `%`, `(*` or `{-`), so files that merely mention a marker in code, strings or later prose (such as tests) are not flagged. A NUL byte in the inspected prefix disables content-marker matching.

Path rules normalize backslashes and a leading `./`. They match whole directory segments and are case-sensitive except for `.DS_Store` and `Thumbs.db`.

</details>

### Settings and allowlists

| Flag | Environment variable | Default |
| --- | --- | --- |
| `--generated=<bool>` | `GITSIZE_GENERATED` (`0` / `1`) | Enabled |
| `--generated-allow <glob>` (repeatable) | `GITSIZE_GENERATED_ALLOW` (comma-separated globs) | Repository `.gitsizeallow`, if present |
| `--generated-strict-weak=<bool>` | `GITSIZE_GENERATED_STRICT_WEAK` (`0` / `1`) | Disabled |

Allowlist precedence is **explicit flags → nonempty environment setting → repository file**. The winning list replaces the lower-priority lists; they are not merged. Allowlisted paths produce no generated-file annotation, reason, or note. They remain subject to size and near-duplicate checks. Invalid boolean values, globs, or repository-file settings are surfaced through an `ask` in the hook; an existing `deny` remains a `deny`. `analyze` returns an error for invalid configuration.

Create an optional `.gitsizeallow` in the repository root, with one glob per line. Blank lines and `#` comments (including trailing comments) are ignored. The file is read-only and capped at **64 KiB**:

```text
# Deliberately checked-in output
dist/**
vendor/**
```

Globs are relative to the repository root and case-sensitive. Both slash styles are accepted. `*` and `?` stay within a path segment; a whole `**` segment spans zero or more directories. A trailing slash allows a directory tree, so `dist/` also covers its descendants.

```bash
gitsize analyze --staged --generated-strict-weak
gitsize analyze --pending --generated-allow 'dist/**' --generated-allow 'vendor/**'
gitsize analyze --pending --generated=false
```

<details>
<summary>Budgets and JSON output</summary>

Production checks retain a **5-second time budget** and a **5,000-path cap**. Skipped work is recorded in CLI report `notes`. Tests can inject different limits; large-tree tests use a 60-second budget without changing production defaults.

Per-file `generated` metadata contains `category`, `confidence` (`strong` or `weak`), `rule`, and `ignored_by_gitignore`. Reports include `generated_files`, a `generated_by_category` count map, and notes as needed.

</details>

### Generated-file limitations

- Path and marker heuristics can misfire; use the allowlist for intentional files.
- Only inspects files being added through the checked staging/commit selection or supplied by a `Write` call; it is not a repository-wide audit.
- **Advisory only: asks, never denies on its own.** Weak evidence normally adds only a note. Size-based denials remain independent.
- Does not remove files already committed, unstage files, or rewrite history.
- Budget exhaustion can skip an advisory. A skip note alone does not trigger a hook decision, so a low-size-risk check can return empty output with exit `0`.

## Repository growth history

`gitsize history` shows how the checked-out branch (`HEAD`) grew: totals, growth by month, and the largest commits and files. It reads local Git data, writes nothing, and never fetches.

```bash
gitsize history
gitsize history --since 2026-01-01 --top 20
gitsize history --since v0.4.0 --json
```

| CLI flag | Environment variable | Default | Meaning / accepted values |
| --- | --- | --- | --- |
| `--repo` | — | `.` | Any directory of the repository |
| `--since` | — | all history | Commits after a revision, or from a date (`YYYY-MM-DD`, `YYYY-MM-DD HH:MM:SS` or RFC 3339; UTC unless it has an offset) |
| `--max-commits` | `GITSIZE_HISTORY_MAX_COMMITS` | `20000` | Newest commits to read, `1`–`10000000` |
| `--budget-seconds` | `GITSIZE_HISTORY_BUDGET_SECONDS` | `20` | Time limit, `1`–`86400` |
| `--top` | — | `10` | Entries in each top list, `1`–`100` |
| `--json` | — | off | Machine-readable output |

An explicit flag overrides its environment variable. Invalid values are errors (exit `2`), never ignored.

<details>
<summary>Sample output</summary>

A repository where a 50 MB file was added in an old commit and deleted later (`--top 1`, some months omitted):

```text
Repository growth: raw (uncompressed) blob bytes, counted at the first commit that adds them

Totals
  commits scanned  23
  blobs counted    22
  raw bytes added  52471606 (50.0 MB)
  scan time        1.33s
  truncated        no

Growth by month (commit date, UTC)
  month       raw added    cumulative
  2026-01           6 B           6 B
  2026-02       50.0 MB       50.0 MB
  2026-03           0 B       50.0 MB
  ...

Top commits by raw bytes added
     50.0 MB  e5762fe78c32  2026-02-10  Test Author  Add model weights (#2)  [PR #2]
              largest: models/weights.bin (50.0 MB)

Top files by raw size (path when first added)
     50.0 MB  e5762fe78c32  models/weights.bin
```

The same scan with `--json` (one month shown):

```json
{
  "metric": "raw (uncompressed) blob bytes",
  "totals": {
    "commits_scanned": 23,
    "blobs_counted": 22,
    "raw_bytes": 52471606,
    "scan_ms": 1691,
    "truncated": false
  },
  "months": [
    {
      "month": "2026-02",
      "raw_bytes": 52428800,
      "cumulative_raw_bytes": 52428806
    }
  ],
  "top_commits": [
    {
      "hash": "e5762fe78c324200739361d482b30405542056d3",
      "date": "2026-02-10T00:00:00Z",
      "author": "Test Author",
      "subject": "Add model weights (#2)",
      "pr": 2,
      "raw_bytes": 52428800,
      "largest_file": {
        "path": "models/weights.bin",
        "raw_bytes": 52428800,
        "commit": "e5762fe78c324200739361d482b30405542056d3"
      }
    }
  ],
  "top_files": [
    {
      "path": "models/weights.bin",
      "raw_bytes": 52428800,
      "commit": "e5762fe78c324200739361d482b30405542056d3"
    }
  ],
  "missing_blobs": 0,
  "notes": []
}
```

</details>

### How growth is attributed

Commits are read parents first. Each blob counts once, at the **first commit that introduces it**, so renames, copies, reverts and re-added files add nothing. A merge is charged only for content that is in none of its parents, such as a conflict resolution; the rest stays with the branch commits. Git LFS files count as their pointer, and submodules count as 0. Months and dates use the committer date in UTC.

With `--since`, older commits are still read (within the limits), so content that already existed is not counted as new. Cumulative totals start at 0.

### Growth history limits

- Sizes are **raw, not packed**. Git compresses and deltas objects, so `.git` and clone sizes are usually smaller.
- **Rewriting history changes the results** (rebase, squash, `git filter-repo`): the report describes the history as it is now. Other branches, tags and stashes are not included.
- **Shallow and partial clones give partial results.** In a shallow clone, the oldest available commits are charged with everything they contained. In a `blob:none` clone, blobs not stored locally are skipped and counted in the notes. A treeless (`tree:0`) clone is an error.
- **Pull request numbers come only from commit subjects**: `(#123)` or `Merge pull request #123`. The GitHub API is never called, so numbers can be missing or wrong.
- Reaching `--max-commits`, the time budget, or a built-in cap of 1,000,000 distinct blobs marks the report as truncated, says why in the notes, and exits `0`. The time budget drops the newest commits, because reading starts at the oldest.
- It is **a report only**: it does not change what the hook asks about or blocks.

## Limitations

- Only Claude Code **Bash, PowerShell and Write tool calls** trigger the hook. PowerShell commands are read with the shell parser when they use plain syntax; variables, script blocks, here-strings or backtick escapes in a command that mentions git staging prompt for confirmation. Manual Git commits bypass it; for those, consider a separate pre-commit check using `gitsize analyze --staged`.
- Bash detection uses **static, best-effort parsing**. Ambiguous selections are estimated from pending files and prompt for confirmation.
- An interpreter one-liner (`python -c`, `node -e`, `ruby -e`, `perl -e`, `php -r`) before `git add`/`git commit` in the same line is **denied**, because it could change files or the index. It is let through only when it provably just prints text: outside string literals it uses nothing but `print`/`console.log`/`puts`/`echo`-style names, and no string interpolates code. Scripts given to `sh -c`, `bash -c`, `cmd /c` or `powershell -Command` that mention git are always treated as able to change the index.
- On Windows, Git Bash paths (`/c/...`, `/cygdrive/c/...`) are mapped to drive paths. Other rooted MSYS paths (`/tmp`, `/usr`) are treated as outside the repository; a `cd`, `-C` or `--work-tree` to a directory that does not exist prompts for confirmation.
- Duplicate detection compares against **HEAD only**, not other staged files or older history.
- Already-compressed ZIP, MP4, and some model formats may share few chunks despite semantic similarity. Chunk overlap does not replace Git's pack delta compression.
- The hook **fails open for non-git commands and other tools (empty stdout, exit `0`)**. For git staging commands, a crashing, missing, inactive or still-building binary, or malformed JSON, surfaces an `ask` confirmation. The first build no longer runs inside the hook call, but if a check itself runs past Claude Code's 30-second hook timeout, Claude Code stops the hook and the action may proceed unchecked. The shim cannot catch this.
- **Still unfixed in v0.4.2** (output from `gitsize hook` built from this release, `GITSIZE_FAILURE_MB=2`, a 3 MB `big.bin` committed on branch `feature`; see [VERIFICATION.md](VERIFICATION.md)):
  - `git merge`, `cherry-pick`, `revert`, `commit-tree` and `am` can create commits without a separate checked `git commit`:
    ```
    Bash 'git merge feature': exit=0 decision=(none, empty stdout)
    Bash 'git cherry-pick feature': exit=0 decision=(none, empty stdout)
    Bash 'git revert --no-edit HEAD': exit=0 decision=(none, empty stdout)
    Bash 'git commit-tree feature^{tree} -m x': exit=0 decision=(none, empty stdout)
    Bash 'git am big.patch': exit=0 decision=(none, empty stdout)
    control, Bash 'git add new.bin' (new 3 MB file): exit=0 decision=deny
    ```
  - The `Edit` tool is not hooked; a large edit is only caught when it is later staged:
    ```
    Edit a.txt with a 3 MB new_string: exit=0 decision=(none, empty stdout)
    ```
  - Configured clean filters (non-LFS) run during analysis, in a temporary object directory, so their own commands can have side effects:
    ```
    clean filter: Bash 'git add f.dat' (2 MB, filter=mark): exit=0 decision=deny; filter ran during the check: True
    ```
  - An `ask` decision needs a person to confirm it, so it stalls in headless or non-interactive runs (`claude -p`). This was not re-run for v0.4.2.
- If a near-duplicate or generated-file deadline expires while measured size risk is low, the skip note stays in the CLI report and does not itself trigger an `ask`. The [tiny-budget regression test](cmd/gitsize/generated_budget_test.go) reproduces exit `0` with both stdout and stderr empty. **A budget skip does not override a completed size-based warning or denial.** This reproduction does not establish why the earlier oversized-file check returned no decision; that cause remains unresolved.
- The 14 Windows test failures tracked in [issue #2](https://github.com/ratuhin1122/gitsize-guard/issues/2) pass as of v0.4.2 on Windows 11 with git 2.44.0, from both PowerShell and Git Bash. The full suite also passes on Linux (go1.27.5 in Docker); it has not been run on macOS. See [VERIFICATION.md](VERIFICATION.md) for recorded checks.
- **Confirmed in a live Claude Code session by an independent tester on Linux (v0.4.0).**

<details>
<summary>Additional bypasses and failure modes</summary>

- A missing working directory, or a `cd`/`-C`/`--work-tree` target that does not exist, asks (v0.4.2). An existing directory outside any Git work tree still yields no decision. Earlier intermittent empty decisions were not conclusively traced to machine load.
- If no binary is available or the binary crashes/produces no output, staging commands receive an `ask`. Unrelated commands and tools fail open.
- Opaque scripts (`bash release.sh`), `make`, `npm run`, `yarn run`, `pnpm run` and `npx` are not inspected. They are assumed to change files, but not the index. So `make build && git add -A` is denied (the files it stages may change first), but `make && git commit -m x`, `npm run build && git commit -m x` and the same with `yarn run`, `pnpm run` or `npx` are **not** denied: the commit records only what is already staged, which is checked. A script that itself runs `git add` slips through.
- **Windows launchers:** `git.exe` and full paths to it, `python.exe`, `py`, `pythonw`, `node.exe`, `bash.exe`/`sh.exe`, `cmd /c` (and Git Bash's `cmd //c`), `powershell -Command` and `pwsh -c` with an inline script are recognised and their scripts checked. `powershell -EncodedCommand`, `-File`, `-WorkingDirectory`, `pwsh script.ps1` and `Start-Process` can't be read: in a Bash command they count as able to change anything, and a PowerShell tool call that mentions git staging asks.
- Content placed in the index by operations such as `git apply --cached`, `git stash pop`, or `git update-index` is checked by a later `git commit`; known index mutations followed by commit in the same command are denied.
- Each `git add` is judged separately. Multiple approved additions can still produce a denied combined commit.
- Partial-clone behaviour has only been tested with git 2.44.0 (see requirements).

</details>

## Roadmap

- Verify the plugin in a live Claude Code session and record the demo.
- Run the v0.4.2 suite on macOS.

## Contributing

Fork the repository, create a branch, and open a pull request. See [CONTRIBUTING.md](CONTRIBUTING.md) for formatting and verification commands.

## Credits

Thanks to **ZAG23** for the v0.2.0 security and correctness work in [PR #1](https://github.com/ratuhin1122/gitsize-guard/pull/1). See [CHANGELOG.md](CHANGELOG.md) for release history.

## License

[MIT](LICENSE).
