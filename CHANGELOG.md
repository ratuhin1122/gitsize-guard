# Changelog

## v0.5.0

- Add `gitsize history`, a read-only report of repository growth: totals, growth by month, and the largest commits and files, as text or JSON (`--json`). Sizes are raw (uncompressed) blob bytes, the metric the guard already uses.
- Count each blob once, at the first commit that introduces it. Renames, copies and re-added files add nothing; a merge is charged only for content in none of its parents. Git LFS files count as their pointer and submodules as 0.
- Add `--since` (revision or date), `--top`, `--max-commits` / `GITSIZE_HISTORY_MAX_COMMITS` (default 20000) and `--budget-seconds` / `GITSIZE_HISTORY_BUDGET_SECONDS` (default 20). Invalid values are errors; reaching a limit marks the report as truncated.
- Never fetch: in a partial clone, blobs not stored locally are skipped and noted, and Git transports are disabled for every call. Shallow clones are noted; treeless clones are an error.
- The hook's decisions are unchanged.

## v0.4.2

- Windows: map Git Bash paths (`/c/...`, `/cygdrive/c/...`) to drive paths before resolving `cd`, `-C`, `--git-dir`, `--work-tree` and pathspecs. Rooted MSYS paths such as `/tmp` count as outside the repository, so a commit message written to `/tmp` is no longer a false denial.
- Normalize command names (directories, `.exe`, case on Windows), so `git.exe`, full paths to it, `python.exe`, `py`, `pythonw`, `node.exe`, `bash.exe` and `sh.exe` are recognised. Read the inline scripts of `cmd /c` (and `//c`), `powershell -Command` and `pwsh -c`.
- A `cd`, `-C` or `--work-tree` target that does not exist now asks instead of being silently skipped.
- Interpreter one-liners that provably only print text (for example `python -c "print('git is fine')"`) no longer cause a denial before `git commit`.
- Guard the PowerShell tool: the hook matcher is now `Bash|PowerShell|Write`. Plain PowerShell commands are analyzed like Bash; variables, script blocks, here-strings, backtick escapes, or unreadable staging forms ask.
- The shim no longer compiles inside a hook call. A missing or outdated build starts in the background under a lock; until the first build finishes, git staging commands ask ("still building") and other commands pass. A failed build is retried after 10 minutes.
- Partial clones: skip near-duplicate candidate discovery with a note instead of reading HEAD's blobs, which made git 2.44.0 fetch them despite `GIT_NO_LAZY_FETCH=1`.
- Generated-file content markers match only in the first 5 lines and at the start of a comment line.
- Make the Windows test suite platform-aware (paths with drive letters, JSON-escaped paths, Git Bash instead of WSL `bash`, `gitsize.exe`); the 14 tests from issue #2 now pass.
- Document `GITSIZE_BIN` requirements (`.cmd` is ignored), the 0 MB threshold behaviour, Windows launcher coverage, and correct the v0.4.1 entry about `make`/`npm run`/`yarn run`/`pnpm run`/`npx`.

## v0.4.1

- Fix interpreter and script wrapper bypass: when an interpreter (`python`, `python3`, `node`, `ruby`, `perl`, `php`, `sh -c`, `bash -c`) is followed in the same command line by `git add`, `git commit`, `git stage`, or `git update-index`, treat index mutations as unseen so the hook denies compound staging.
- Correction (v0.4.2): this entry originally also listed `make`, `npm run`, `yarn run`, `pnpm run` and `npx`. Those are treated as changing files but not the index, so they are denied before `git add`, but **not** before a bare `git commit` (confirmed by an independent Windows audit). The README's Limitations section describes this.
- Quoted script arguments (such as `python3 -c "..."` or `node -e "..."`) that contain the word `git` now count as potential index mutations.
- Support `git update-index --add` and `--cacheinfo` forms during shell command parsing.
- Add hook fail-safe: when the gitsize binary crashes or produces no output on a command that stages or commits with Git, emit an `ask` decision instead of silently failing open.
- Emit an `ask` decision when reading a malformed hook JSON payload on Git staging commands. Unrelated commands and tools continue to fail open.
- Fix multi-line JSON payload command extraction in the shell shim fallback using standard POSIX `tr` whitespace flattening.
- Update documentation limitations to note hook timeout behaviors, non-git fail-open semantics, and confirmation in a live session on Linux.

## v0.4.0

- Skip generated-file classification for exact HEAD paths and Git-detected staged renames, including modified logs, launcher scripts, and content markers; retain detection for new copies.
- Demote logs, source maps, minified assets, native binaries/object files, and the `coverage` directory to weak evidence. Weak matches alone appear in CLI output only; the hook stays silent unless strict-weak mode is enabled.
- Add Taintwatch regressions for intentional tracked logs and `bin/` files, rename coverage, and hook-silence checks for ambiguous new files.
- Add advisory generated-file awareness for selected working-tree files, staged blobs, and in-memory Write payloads, using path rules and generated-code markers in the first 2048 bytes.
- Distinguish strong evidence (ask at low size risk) from weak evidence (notes by default), suppress matched folders already tracked in HEAD, and aggregate findings by category with counts and total file size.
- Treat ignored files being force-added as strong evidence. Include already-staged paths selected by `git add` as advisory-only entries without adding to measured growth.
- Add generated-file flags and environment variables, strict-weak mode, and glob allowlists with flag-over-environment-over-file precedence. Read optional `.gitsizeallow` files with a 64 KiB cap and surface invalid settings in hook decisions.
- Add per-file generated metadata and report-level counts while preserving growth and existing medium/high size risk. Generated-file advice never causes a denial on its own.
- Keep production resource defaults at 5 seconds and 5000 paths; inject generous test budgets and retain dedicated tiny-budget skip coverage. Record the unchanged empty-output/exit-zero fail-open path when advisory work expires.
- Add integration coverage for staged dependency trees, HEAD suppression, ignored force-adds, Write headers, allowlists, combined near-duplicate advice, and SHA-256 checksums of every `.git` file.
- Record three consecutive uncached full race runs matching the 14 known Windows baseline failures, with no new failures, races, panics, or test timeouts. Live Claude Code session testing has not been performed.

## v0.3.0

- Add advisory near-duplicate detection for working-tree files, staged blobs, and Write payloads, using deterministic content-defined chunking and SHA-256 chunk hashes.
- Compare eligible files with up to five similarly sized blobs in HEAD, with a 512 MiB read allowance, a 5-second deadline, and notes for skipped candidates.
- Close candidate-stream pipes on cancellation and bound subprocess waiting so a blocked Git stream cannot outlive the check deadline indefinitely.
- Include per-file similarity metadata and report-level near-duplicate counts. Raise low risk to medium for matching copies while preserving measured growth and existing medium/high risk decisions.
- Add near-duplicate CLI flags and environment settings, validate their values, and surface configuration errors in hook permission decisions.
- Add deterministic comparison tests and integration coverage for modified copies, unrelated files, minimum sizes, budget exhaustion, and checksums of every file under `.git` to verify analysis leaves repository contents unchanged.

## v0.2.0

- Incorporate the hook security and correctness fixes contributed by **ZAG23** in [PR #1](https://github.com/ratuhin1122/gitsize-guard/pull/1).
- Prevent execution of repository-supplied hook binaries; use trusted absolute paths or an isolated offline build of the plugin's source.
- Keep analysis from writing repository objects, closing the blocked-file retry bypass, and disable lazy fetching during Git queries.
- Resolve Bash staging and commit selections, measure Write payload content, account for Git LFS pointers, and expose visible deny/ask decisions and threshold configuration errors.
- Make the repository installable as a Claude Code plugin and marketplace, with quoted hook paths and explicit Git Bash selection on Windows.
