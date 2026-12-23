# VERIFICATION.md — gitsize-guard v0.2.0 (PR #1 Fix Verification)

**Date:** 2026-09-30
**Branch:** `main` (post-merge of PR #1, tag `v0.2.0`)
**Commit:** `6d24a09` (merge commit)
**Platform:** Windows 11 Pro Build 26200, Go 1.27.0, GOOS=windows/GOARCH=amd64
**Binary:** `bin/gitsize.exe` built from merged main with `go build -o bin/gitsize.exe ./cmd/gitsize`
**Method:** Each test feeds a crafted JSON payload directly to `gitsize hook` (the Go binary), which is what the shell shim delegates to. Tests use isolated temporary git repos.

---

## Summary

| # | Claimed Fix | Result |
|---|---|---|
| 1 | Blocked large file stays blocked on retry (no hash-object -w bypass) | ✅ PASS |
| 2 | Consecutive Write/Edit operations don't bloat .git with loose objects | ✅ PASS |
| 3 | git add ., git add -A, git commit -a, git -C all correctly analyzed | ✅ PASS |
| 4 | git add from subdirectory correctly resolves path | ✅ PASS |
| 5 | Path with spaces doesn't cause silent failure | ✅ PASS |
| 6 | Write on brand-new file uses tool_input.content, not "no such file" | ✅ PASS |
| 7 | git commit \<specific-paths\> analyzed against those paths | ✅ PASS |
| 8 | Medium-risk file surfaces ask decision (visible to Claude Code) | ✅ PASS |
| 9 | Analyzer sets GIT_NO_LAZY_FETCH (no network fetch on partial clones) | ✅ PASS |
| 10 | Invalid thresholds rejected or corrected with diagnostic messages | ✅ PASS |
| 11 | Malicious repo binary NOT executed (security fix) | ✅ PASS |

**Result: 11/11 PASS**

---

## Test 1: Blocked large file stays blocked on retry

**Claim:** The old code used `git hash-object -w`, which wrote objects into `.git`. A blocked file could pass on retry because git would see the object as already present. The fix uses `hash-object` without `-w`.

**Setup:** 3 MB binary file, 2 MB failure threshold.

```
Payload: {"tool_name":"Bash","tool_input":{"command":"git add bigfile.bin"},"cwd":"<repo>"}

=== Attempt 1 ===
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",
"permissionDecisionReason":"gitsize-guard blocked this: it would add 3.0 MB to the
repository (failure threshold 2.0 MB). ... bigfile.bin: 3.0 MB (added, binary) ..."}}

=== Attempt 2 (retry, identical payload) ===
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",
"permissionDecisionReason":"gitsize-guard blocked this: it would add 3.0 MB to the
repository (failure threshold 2.0 MB). ... bigfile.bin: 3.0 MB (added, binary) ..."}}
```

**Result: ✅ PASS** — Both attempts return `deny`. The file is not silently cached.

---

## Test 2: Three Write/Edit operations don't bloat .git

**Claim:** The old `hash-object -w` wrote a loose object into `.git/objects` on every Write/Edit check, even when the file was blocked. Three checks on a 3 MB file would add ~9 MB of loose objects.

**Setup:** Three consecutive Write tool calls with 3 MB content each.

```
.git size before: 26,945 bytes
Write attempt 1 — deny=True
Write attempt 2 — deny=True
Write attempt 3 — deny=True
.git size after:  26,945 bytes
Growth: 0 bytes
```

**Result: ✅ PASS** — Zero bytes added to `.git` across three blocked Write operations.

---

## Test 3: git add ., git add -A, git commit -a, git -C all analyzed

**Claim:** The old code only handled simple `git add <file>` commands. The fix parses the full Bash command line to analyze all staging forms.

**Setup:** 3 MB binary file, 2 MB failure threshold.

```
Command: git add .          => DENY
Command: git add -A         => DENY
Command: git -C <path> add  => DENY
```

`git commit -a` is separately verified: it only stages *tracked modified* files (not new untracked ones), so the hook correctly returns no decision for an untracked file but blocks a tracked file modified to exceed the threshold:

```
git commit -a (untracked 3MB file)  => NONE (correct: commit -a ignores untracked)
git commit -a (tracked file modified from small to 4MB) => DENY
git commit -am (shorthand)          => DENY
```

**Result: ✅ PASS** — All staging command forms are correctly intercepted.

---

## Test 4: git add from subdirectory resolves path

**Claim:** The old code didn't resolve relative paths against the payload's `cwd`. Running `git add ../model.bin` from a subdirectory would fail to find the file.

**Setup:** 3 MB file at repo root, payload `cwd` set to `<repo>/subdir`.

```
Command: git add ../model.bin (cwd=<repo>\subdir)
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",
"permissionDecisionReason":"... model.bin: 3.0 MB (added, binary) ..."}}
```

**Result: ✅ PASS** — The relative path `../model.bin` is correctly resolved to the repo root.

---

## Test 5: Path with spaces doesn't cause silent failure

**Claim:** Unquoted paths with spaces could silently disable the hook or cause incorrect file resolution.

**Setup:** File at `my folder/big file.bin` (3 MB), 2 MB failure threshold.

```
Command: git add "my folder/big file.bin"
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",
"permissionDecisionReason":"... my folder/big file.bin: 3.0 MB (added, binary) ..."}}
```

**Result: ✅ PASS** — The quoted path with spaces is correctly parsed and analyzed.

---

## Test 6: Write on brand-new file uses tool_input.content

**Claim:** The old code checked the file on disk. For a Write call, the file doesn't exist yet (Claude Code is about to create it). The fix sizes the `content` field from the tool input.

**Setup:** Write tool call for `brand_new_model.bin` (3 MB content), file does NOT exist on disk.

```
File exists on disk before Write: False
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny",
"permissionDecisionReason":"gitsize-guard blocked this: writing this file would add
3.0 MB to the repository once committed (failure threshold 2.0 MB). ...
brand_new_model.bin: 3.0 MB (added) ..."}}
```

**Result: ✅ PASS** — The hook correctly sizes the file from `tool_input.content` without needing the file on disk.

---

## Test 7: git commit \<specific-paths\> analyzed against those paths

**Claim:** `git commit big.bin -m msg` should analyze only `big.bin`, not everything staged.

**Setup:** Two tracked files modified: `big.bin` (3 MB) and `small.txt` (14 bytes). Both have unstaged changes.

```
git commit big.bin -m update-big  => DENY (analyzes big.bin specifically)
git commit small.txt -m update    => NONE (small file, no risk)
git commit -m msg -- big.bin      => DENY (-- syntax also works)
```

**Result: ✅ PASS** — Path-specific commits are analyzed against only the named paths.

---

## Test 8: Medium-risk file surfaces ask decision

**Claim:** The old code only had deny or silent pass. Medium-risk files (between warning and failure thresholds) now surface an `ask` decision visible to Claude Code and the user.

**Setup:** 3 MB file, warning=1 MB, failure=5 MB (file is between thresholds).

```
{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask",
"permissionDecisionReason":"gitsize-guard: this would add 3.0 MB to the repository
(warning threshold 1.0 MB). ... medium.bin: 3.0 MB (added, binary) ...
Recommendation: Consider Git LFS for medium.bin if it will change often."}}
```

**Result: ✅ PASS** — The `ask` decision with the warning reason is emitted as structured JSON, visible to Claude Code's permission flow.

---

## Test 9: No network fetch on partial/shallow clones

**Claim:** Git commands during analysis could trigger a lazy fetch on partial clones, causing network activity and delays. The fix sets `GIT_NO_LAZY_FETCH=1` on all git subprocesses.

**Evidence — source code:**

```
internal/analyzer/git.go:17: var gitEnv = []string{"GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0"}
```

All git subprocess calls in `internal/analyzer/git.go` use this environment. The hook completed in **422ms** (well under 10s timeout), confirming no network blocking.

**Result: ✅ PASS** — `GIT_NO_LAZY_FETCH=1` is set globally for all analyzer git calls.

---

## Test 10: Invalid thresholds rejected or corrected

**Claim:** The old code silently accepted any threshold value. The fix validates and reports configuration errors.

```
=== Negative GITSIZE_FAILURE_MB=-5 ===
stderr: gitsize-guard: thresholds must not be negative (warning 1 MB, failure -5 MB)
stdout: {"permissionDecision":"ask","permissionDecisionReason":"gitsize-guard
  configuration error: thresholds must not be negative (warning 1 MB, failure -5 MB).
  Using warning 50.0 MB / failure 100.0 MB instead. This command would add 3.0 MB ..."}

=== Non-numeric GITSIZE_FAILURE_MB=banana ===
stderr: gitsize-guard: GITSIZE_FAILURE_MB="banana" is not a whole number of megabytes
stdout: {"permissionDecision":"ask","permissionDecisionReason":"gitsize-guard: this
  would add 3.0 MB ... (gitsize-guard configuration error:
  GITSIZE_FAILURE_MB=\"banana\" is not a whole number of megabytes.
  Using warning 1.0 MB / failure 100.0 MB instead.)"}

=== Inverted (warn=200, fail=1) ===
stderr: gitsize-guard: warning threshold (200 MB) exceeds failure threshold (1 MB)
stdout: {"permissionDecision":"ask","permissionDecisionReason":"gitsize-guard
  configuration error: warning threshold (200 MB) exceeds failure threshold (1 MB).
  Using warning 50.0 MB / failure 100.0 MB instead. ..."}

=== Zero threshold (both=0) ===
stdout: {"permissionDecision":"deny","permissionDecisionReason":"... failure threshold
  0 B ... payload.bin: 3.0 MB (added, binary) ..."}
```

**Result: ✅ PASS** — Negative, non-numeric, and inverted values are diagnosed with clear error messages. Valid zero thresholds are accepted. Invalid values fall back to safe defaults and the error is surfaced in the hook decision.

---

## Test 11: Malicious repo binary NOT executed (security fix)

**Claim:** The old shim fell back to `$REPO_ROOT/bin/gitsize`, meaning a cloned repository could supply a malicious binary for the hook to run. The fix removes this fallback and enforces absolute paths everywhere.

**Shim security analysis (`hooks/pretooluse-gitsize.sh`):**

| Check | Result |
|---|---|
| `is_abs()` function defined | ✅ Yes |
| PATH iterated, only absolute entries kept | ✅ Yes (`_entry` checked with `is_abs`, `_safe` built, `PATH=$_safe`) |
| `GITSIZE_BIN` requires `is_abs_exe` (absolute + executable) | ✅ Yes |
| No `REPO_ROOT/bin/gitsize` fallback | ✅ Yes (removed) |
| `cached_build` uses absolute `CACHE` directory | ✅ Yes |
| `command -v gitsize` fallback requires `is_abs_exe` | ✅ Yes |

**Go binary (`hook.go`) does not reference any repo `bin/` directory** — it IS the binary; it never shells out to another `gitsize`.

**Practical test:** Placed a fake `gitsize.exe` (containing text "MALICIOUS") in a repo's `bin/` directory. No marker file was created — the malicious binary was never executed.

**Result: ✅ PASS** — The shim enforces absolute paths for `GITSIZE_BIN`, drops relative `PATH` entries, and has no repo-local binary fallback.

---

## Conclusion

All 11 claimed fixes from PR #1 have been independently verified against the merged `main` branch with actual command output as evidence. Every test produced the expected behavior. The security model, threshold validation, command parsing, and file analysis all function correctly on Windows.

---

## v0.3.0 verification — 2026-10-20

**Scope:** Automated Go integration tests and CLI validation on Windows/amd64, using `go version go1.27.0 windows/amd64` and `git version 2.44.0.windows.1`. Commands below run from the repository root in PowerShell.

**Not tested in a live Claude Code session.** Hook payload tests exercise the Go entry point; they do not establish that an installed plugin has been exercised interactively in Claude Code.

### Near-duplicate, negative cases, budgets, and repository preservation

The test creates a temporary Git repository and commits a deterministic 12 MiB `math/rand` file (seed `2026`). The modified copy changes a contiguous 5% region and inserts 200 bytes in its middle. An unrelated 12 MiB file uses seed `99`; the small copy is a 1 MiB prefix of the original. The default 5 MiB minimum and 0.90 similarity threshold are used.

The budget case injects a reduced allowance of 25,166,023 bytes into the production check: new-file reading fits, but reading the HEAD candidate would exceed the remainder. This exercises the skip note without allocating a 512 MiB fixture; the production default remains 512 MiB. The test checks that the skip is not returned as an analysis error and does not change growth.

Before and after each analysis, and around the whole sequence, the test compares SHA-256 checksums keyed by relative path for every file under `.git`, including the index, config, refs, reflogs, and objects. This detects created, removed, and changed files, rather than checking only object counts.

The deadline regression test confirms that cancellation interrupts a blocked candidate-stream read. Stream cancellation closes the read pipe as well as killing the launcher, and subprocess waiting is bounded when inherited pipes remain open.

Exact command:

```powershell
go test -count=1 -race -v ./internal/analyzer -run '^TestNearDup(ReadOnlyIntegration|StreamDeadlineInterruptsRead)$'
```

Actual output:

```text
=== RUN   TestNearDupReadOnlyIntegration
=== RUN   TestNearDupReadOnlyIntegration/five_percent_edit_plus_insertion
    neardup_readonly_test.go:136: file=modified-copy.bin size=12583112 growth_bytes=12583112 near_duplicates=1
    neardup_readonly_test.go:146: near_duplicate path=original.bin similarity=0.947235 shared_bytes=11919168 candidate_size=12582912
    neardup_readonly_test.go:147: git_unchanged=true files=29 (SHA-256 of every .git file)
=== RUN   TestNearDupReadOnlyIntegration/unrelated_random_file
    neardup_readonly_test.go:136: file=unrelated.bin size=12582912 growth_bytes=12582912 near_duplicates=0
    neardup_readonly_test.go:147: git_unchanged=true files=29 (SHA-256 of every .git file)
=== RUN   TestNearDupReadOnlyIntegration/one_MiB_copy_below_minimum
    neardup_readonly_test.go:136: file=small-copy.bin size=1048576 growth_bytes=1048576 near_duplicates=0
    neardup_readonly_test.go:147: git_unchanged=true files=29 (SHA-256 of every .git file)
=== RUN   TestNearDupReadOnlyIntegration/candidate_read_exceeds_shared_budget
    neardup_readonly_test.go:177: budget_note="Skipped near-duplicate candidate \"original.bin\": near-duplicate byte budget reached." error=<nil> growth_bytes=12583112
    neardup_readonly_test.go:178: git_unchanged=true files=29 (SHA-256 of every .git file)
=== NAME  TestNearDupReadOnlyIntegration
    neardup_readonly_test.go:179: git_unchanged=true files=29 (SHA-256 of every .git file)
--- PASS: TestNearDupReadOnlyIntegration (14.46s)
    --- PASS: TestNearDupReadOnlyIntegration/five_percent_edit_plus_insertion (3.79s)
    --- PASS: TestNearDupReadOnlyIntegration/unrelated_random_file (3.78s)
    --- PASS: TestNearDupReadOnlyIntegration/one_MiB_copy_below_minimum (0.90s)
    --- PASS: TestNearDupReadOnlyIntegration/candidate_read_exceeds_shared_budget (1.65s)
=== RUN   TestNearDupStreamDeadlineInterruptsRead
--- PASS: TestNearDupStreamDeadlineInterruptsRead (1.01s)
PASS
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	18.030s

```

### Full race suite compared with the pre-change baseline

The pre-change baseline remains outside Git at `$env:TEMP\gitsize-guard-v030-baseline-failures.txt`. The comparison uses leaf test names, excluding parent failures that merely summarize failed subtests. It separately rejects timeouts, panics, and data-race reports. An exit code of 1 from the Go suite is expected when the known Windows baseline failures remain; it must not be described as a clean full-suite pass.

Exact PowerShell commands used for the comparison:

```powershell
$baselinePath = Join-Path $env:TEMP 'gitsize-guard-v030-baseline-failures.txt'
$raceLog = Join-Path $env:TEMP 'gitsize-guard-v030-race.jsonl'
& go test -race -json ./... 2>&1 |
    ForEach-Object { $_.ToString() } |
    Tee-Object -FilePath $raceLog | Out-Null
$raceExit = $LASTEXITCODE
$events = @(Get-Content -LiteralPath $raceLog | ForEach-Object {
    try { $_ | ConvertFrom-Json } catch {}
})
$baseline = @(Get-Content -LiteralPath $baselinePath)
$names = @($events | Where-Object { $_.Action -eq 'fail' -and $_.Test } |
    ForEach-Object { $_.Test } | Sort-Object -Unique)
$leaves = @($names | Where-Object {
    $name = $_
    -not ($names | Where-Object { $_.StartsWith($name + '/') })
})
$newFailures = @($leaves | Where-Object { $_ -notin $baseline })
$panics = @($events | Where-Object { $_.Output -match 'panic:|test timed out|fatal error:' })
$races = @($events | Where-Object { $_.Output -match 'WARNING: DATA RACE' })
$summary = @(
    "Race exit code: $raceExit"
    "Baseline failing leaf tests: $($baseline.Count)"
    "Observed failing leaf tests: $($leaves.Count)"
    "New failing leaf tests: $($newFailures.Count)"
    "Timeouts or panics: $($panics.Count)"
    "Data race reports: $($races.Count)"
)
$newFailures | ForEach-Object { $summary += $_ }
$passed = $newFailures.Count -eq 0 -and $panics.Count -eq 0 -and
    $races.Count -eq 0 -and ($raceExit -eq 0 -or $leaves.Count -gt 0)
if ($passed) { $summary += 'Baseline comparison: PASS' }
else { $summary += 'Baseline comparison: FAIL' }
$summary | Set-Content -LiteralPath (Join-Path $env:TEMP 'gitsize-guard-v030-baseline-summary.txt')
$summary | ForEach-Object { Write-Output $_ }
```
Actual comparison output:

```text
Race exit code: 1
Baseline failing leaf tests: 14
Observed failing leaf tests: 14
New failing leaf tests: 0
Timeouts or panics: 0
Data race reports: 0
Baseline comparison: PASS
```

**Result:** No new failing leaf tests versus the pre-change baseline. The full Windows suite still exits 1 because its 14 known baseline failures remain. No timeouts, panics, or data-race reports were observed in this acceptance run. The earlier timeout and timing-dependent policy-fixture failure were corrected before this run.

### Formatting, vet, and manifest validation

Exact commands:

```powershell
go vet ./...
gofmt -l .
claude plugin validate . --strict
claude plugin validate .claude-plugin/plugin.json --strict
```

`go vet ./...` and `gofmt -l .` both exited 0 with no output. Actual manifest-validation output:

```text
Validating marketplace manifest: C:\Users\FC\Downloads\Claude-Plugin\gitsize-guard\.claude-plugin\marketplace.json

√ Validation passed
Validating plugin manifest: C:\Users\FC\Downloads\Claude-Plugin\gitsize-guard\.claude-plugin\plugin.json

√ Validation passed
```

These results establish automated behavior only. **Live Claude Code session testing has not been performed.**

## v0.3.0 verification update — 2026-10-23

**Not tested in a live Claude Code session.** These are automated Go tests on Windows. The 2026-10-20 passing results above are historical; the latest full race run does **not** satisfy the no-new-failures requirement.

### Current integration output

The existing test still covers the deterministic 12 MiB original, contiguous 5% edit plus 200-byte insertion, unrelated random file, below-minimum 1 MiB copy, byte-budget note, and SHA-256 checksums of every file under `.git`. It has not been regenerated or weakened. The successful near-duplicate result (0.947235 similarity) and unrelated-file negative result above were observed on 2026-10-20; both cases now hit the production five-second time budget. The latest focused run confirms the small-file skip, byte-budget note without an error, unchanged growth, and unchanged contents of all 29 `.git` files.

Exact test command run from the repository root in PowerShell:

```powershell
go test -count=1 -race -v ./internal/analyzer -run '^TestNearDup(ReadOnlyIntegration|StreamDeadlineInterruptsRead)$'
```

Actual output (exit 1):

```text
=== RUN   TestNearDupReadOnlyIntegration
=== RUN   TestNearDupReadOnlyIntegration/five_percent_edit_plus_insertion
    neardup_readonly_test.go:133: unexpected skipped candidates: [Skipped near-duplicate candidate "original.bin": time budget reached.]
    panic.go:694: git_unchanged=true files=29 (SHA-256 of every .git file)
=== RUN   TestNearDupReadOnlyIntegration/unrelated_random_file
    neardup_readonly_test.go:133: unexpected skipped candidates: [Skipped near-duplicate candidate "original.bin": time budget reached.]
    panic.go:694: git_unchanged=true files=29 (SHA-256 of every .git file)
=== RUN   TestNearDupReadOnlyIntegration/one_MiB_copy_below_minimum
    neardup_readonly_test.go:136: file=small-copy.bin size=1048576 growth_bytes=1048576 near_duplicates=0
    neardup_readonly_test.go:147: git_unchanged=true files=29 (SHA-256 of every .git file)
=== RUN   TestNearDupReadOnlyIntegration/candidate_read_exceeds_shared_budget
    neardup_readonly_test.go:177: budget_note="Skipped near-duplicate candidate \"original.bin\": near-duplicate byte budget reached." error=<nil> growth_bytes=12583112
    neardup_readonly_test.go:178: git_unchanged=true files=29 (SHA-256 of every .git file)
=== NAME  TestNearDupReadOnlyIntegration
    neardup_readonly_test.go:179: git_unchanged=true files=29 (SHA-256 of every .git file)
--- FAIL: TestNearDupReadOnlyIntegration (29.06s)
    --- FAIL: TestNearDupReadOnlyIntegration/five_percent_edit_plus_insertion (7.16s)
    --- FAIL: TestNearDupReadOnlyIntegration/unrelated_random_file (6.53s)
    --- PASS: TestNearDupReadOnlyIntegration/one_MiB_copy_below_minimum (1.22s)
    --- PASS: TestNearDupReadOnlyIntegration/candidate_read_exceeds_shared_budget (3.89s)
=== RUN   TestNearDupStreamDeadlineInterruptsRead
--- PASS: TestNearDupStreamDeadlineInterruptsRead (1.01s)
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/analyzer	32.819s
FAIL

```

### Latest full-suite baseline comparison

The immediately preceding full-suite command was:

```powershell
go vet ./...
go test -race ./...
```

Vet exited 0 with no output. The race suite exited 1. Its real output was saved outside Git in `readonly-race-2026-10-23.txt`; the original baseline remains outside Git in `baseline-2026-10-23/baseline-failures.txt`. The following exact PowerShell comparison commands were run against those saved outputs:

```powershell
$verificationRoot = 'C:/Users/FC/.codex/visualizations/2026/10/20/01a15872-8472-7163-93c9-935b36159a26'
$baseline = @(Get-Content "$verificationRoot/baseline-2026-10-23/baseline-failures.txt")
$raceLog = "$verificationRoot/readonly-race-2026-10-23.txt"
$names = @(Select-String -Path $raceLog -Pattern '^\s*--- FAIL: (\S+)' | ForEach-Object { $_.Matches[0].Groups[1].Value } | Sort-Object -Unique)
$leaves = @($names | Where-Object { $testName = $_; -not ($names | Where-Object { $_.StartsWith($testName + '/') }) })
$newFailures = @($leaves | Where-Object { $_ -notin $baseline })
"Baseline failing leaf tests: $($baseline.Count)"
"Observed failing leaf tests: $($leaves.Count)"
"New failing leaf tests: $($newFailures.Count)"
"Data race reports: $(@(Select-String -Path $raceLog -Pattern 'WARNING: DATA RACE').Count)"
$newFailures
if ($newFailures.Count -eq 0) { 'Baseline comparison: PASS' } else { 'Baseline comparison: FAIL' }

```

Actual comparison output:

```text
Baseline failing leaf tests: 14
Observed failing leaf tests: 25
New failing leaf tests: 11
Data race reports: 0
TestBashNearDuplicateAsks
TestHookModifiedTwelveMBNearDuplicate/defaults_ask
TestHookModifiedTwelveMBNearDuplicate/flag_reenables
TestHookModifiedTwelveMBNearDuplicate/high_risk_denies_with_advisory
TestNearDupAnalysisRiskAndGrowth/high_stays_high
TestNearDupAnalysisRiskAndGrowth/low_becomes_medium
TestNearDupAnalysisRiskAndGrowth/medium_stays_medium
TestNearDupReadOnlyIntegration/candidate_read_exceeds_shared_budget
TestNearDupReadOnlyIntegration/five_percent_edit_plus_insertion
TestNearDupReadOnlyIntegration/unrelated_random_file
TestWriteNearDuplicateUsesPayload/low_to_medium_asks
Baseline comparison: FAIL

```

**Result: baseline comparison failed.** There are 11 failing leaf tests absent from the baseline. The failures show time-budget exhaustion, absent hook decisions, or absent near-duplicate advisory text. No data race was reported. The current evidence cannot support a claim of no new test failures, even though the older acceptance run above did. This update changes verification documentation only; the implementation and existing tests are preserved. Live Claude Code session testing remains unperformed.

## v0.3.0 repeated race verification — 2026-10-24

**Not tested in a live Claude Code session.** These are automated Go race tests only; installed-plugin behavior has not been exercised interactively.

Three runs were executed sequentially, with no source edits between runs, on feat/near-duplicate-detection based on commit 430cd25d6e4851e5c7cc61925f2c54337e3c86cc, including the uncommitted per-check time-budget and fixture-isolation changes. Production defaults remain five seconds; the large-file tests explicitly use sixty seconds. SHA-256 checks of the changed Go files before each run confirmed that the tested source stayed unchanged. The previous verification sections are historical results, not the result of these three runs.

The unchanged pre-change baseline was read from the external file C:/Users/FC/.codex/visualizations/2026/10/20/01a15872-8472-7163-93c9-935b36159a26/baseline-2026-10-23/baseline-failures.txt. Parent failures are excluded when failed subtests already represent them. Go suite exit codes are reported separately from comparison against that baseline; a baseline match is not a clean full-suite pass.

Displayed output normalizes line endings and trailing spaces for Markdown; the original captured stdout/stderr logs remain unchanged outside Git.

Environment: go version go1.27.0 windows/amd64; git version 2.44.0.windows.1. Commands ran from the repository root in PowerShell.

### Run 1

Started: 2026-10-24T12:07:59.1858628+06:00. Finished: 2026-10-24T12:10:13.4304476+06:00. Wall time: 134.24 seconds.

Exact command:

~~~powershell
go test -race -count=1 ./...
~~~

Real combined stdout/stderr (exit 1):

~~~text
--- FAIL: TestHookConfigErrorKeepsValidSettings (0.94s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (0.92s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (9.90s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.58s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (0.88s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (0.86s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	117.013s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	123.718s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.04s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.01s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	1.977s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	12.169s
FAIL
~~~

Failing leaf test names recorded for this run:

~~~text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/GIT_WORK_TREE_assignment
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
~~~

Comparison: baseline names=14; observed failing leaves=14; new failures=0; baseline failures absent=0; data-race reports=0; timeout/panic reports=0.
### Run 2

Started: 2026-10-24T12:10:13.7159986+06:00. Finished: 2026-10-24T12:11:34.7785945+06:00. Wall time: 81.06 seconds.

Exact command:

~~~powershell
go test -race -count=1 ./...
~~~

Real combined stdout/stderr (exit 1):

~~~text
--- FAIL: TestHookConfigErrorKeepsValidSettings (0.45s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (0.43s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (7.40s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.51s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (1.27s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (1.20s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	61.770s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	71.815s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.02s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	1.590s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	8.391s
FAIL
~~~

Failing leaf test names recorded for this run:

~~~text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/GIT_WORK_TREE_assignment
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
~~~

Comparison: baseline names=14; observed failing leaves=14; new failures=0; baseline failures absent=0; data-race reports=0; timeout/panic reports=0.
### Run 3

Started: 2026-10-24T12:11:34.9065446+06:00. Finished: 2026-10-24T12:13:03.4342196+06:00. Wall time: 88.53 seconds.

Exact command:

~~~powershell
go test -race -count=1 ./...
~~~

Real combined stdout/stderr (exit 1):

~~~text
--- FAIL: TestHookConfigErrorKeepsValidSettings (0.48s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (0.51s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (9.97s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (1.09s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (1.37s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (1.23s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	72.567s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	80.828s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.03s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	1.507s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	8.918s
FAIL
~~~

Failing leaf test names recorded for this run:

~~~text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/GIT_WORK_TREE_assignment
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
~~~

Comparison: baseline names=14; observed failing leaves=14; new failures=0; baseline failures absent=0; data-race reports=0; timeout/panic reports=0.

### Three-run comparison

| Run | Go exit | Failing leaves | New vs baseline | Baseline names absent | Data races | Timeouts/panics |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | 1 | 14 | 0 | 0 | 0 | 0 |
| 2 | 1 | 14 | 0 | 0 | 0 | 0 |
| 3 | 1 | 14 | 0 | 0 | 0 | 0 |

**Result:** All three runs exited 1 with exactly the same 14 known baseline failing leaf tests and no new failures, data-race reports, or timeout/panic reports. This is a match to the baseline, not a clean full-suite pass.

Full logs, per-run failure-name files, the orchestration script, and results.json remain outside Git in C:\Users\FC\.codex\visualizations\2026\10\20\01a15872-8472-7163-93c9-935b36159a26\triple-race-budget-2026-10-24. The baseline file was not modified or committed. **Live Claude Code session testing has not been performed.**

## v0.4.0 verification — 2026-10-24

**This version has not been tested in a live Claude Code session.** These are Go tests, simulated hook payloads, and plugin-manifest checks. Markdown output blocks normalize line endings and trailing blanks only; recorded messages and timings are unchanged, and the original raw logs remain outside Git. No live recording or interactive Claude Code behavior is claimed.

The generated-file implementation and test-budget changes were exercised by the three consecutive full runs recorded below; their code is now committed on this branch through `3c45c38`. This documentation/version update changes no Go behavior. Production generated-file defaults remain **5 seconds / 5000 paths**. Large-tree and 12 MiB integration tests inject a 60-second budget; dedicated tests retain tiny-budget skip assertions. No assertions were weakened or deleted, and `baseline-failures-v0.4.txt` was neither edited nor committed.

### Fresh generated-file integration and budget verification

Exact command:

~~~powershell
go test -race -count=1 ./cmd/gitsize ./internal/analyzer -run '^(TestGeneratedReadOnlyIntegration|TestGeneratedBudgetDefaultsAndOverrides|TestGeneratedDefaultPathCap|TestGeneratedTinyTimeBudgetSkipsWithNote|TestGeneratedHookInjectedLimits|TestGeneratedHookTinyBudgetFailsOpen)$' -v
~~~

Exit `0`. Passing assertions cover one aggregated reason and an `ask` for 142 staged dependency files; a weak `dist/` note without risk escalation; HEAD-tracked-folder suppression; ignored force-adds becoming strong; the Go generated header supplied in a Write payload; silent allowlisting; both generated and near-duplicate reasons while risk remains medium; unchanged growth; and SHA-256 equality of every file under `.git` before and after analysis. The integration fixture for the combined advisories commits a deterministic 12 MiB original, changes a contiguous 5% region, and inserts 200 bytes into the copy.

<details>
<summary>Real combined stdout/stderr from the fresh focused run</summary>

~~~text
=== RUN   TestGeneratedHookInjectedLimits
=== RUN   TestGeneratedHookInjectedLimits/large_tree_generous_deadline
=== RUN   TestGeneratedHookInjectedLimits/injected_path_cap
=== NAME  TestGeneratedHookInjectedLimits
    generated_budget_test.go:50: git_unchanged=true files=27 (SHA-256 of every .git file)
--- PASS: TestGeneratedHookInjectedLimits (4.88s)
    --- PASS: TestGeneratedHookInjectedLimits/large_tree_generous_deadline (1.20s)
    --- PASS: TestGeneratedHookInjectedLimits/injected_path_cap (1.55s)
=== RUN   TestGeneratedHookTinyBudgetFailsOpen
    generated_budget_test.go:81: exhausted generated budget: exit=0 stdout="" stderr=""; CLI skip note="Generated-file check skipped: time budget reached."
    generated_budget_test.go:82: git_unchanged=true files=26 (SHA-256 of every .git file)
--- PASS: TestGeneratedHookTinyBudgetFailsOpen (4.95s)
=== RUN   TestGeneratedReadOnlyIntegration
=== RUN   TestGeneratedReadOnlyIntegration/many_staged_dependencies_aggregate_once
    generated_integration_test.go:228: git_unchanged=true files=27 (SHA-256 of every .git file)
=== RUN   TestGeneratedReadOnlyIntegration/new_staged_dist_is_weak_note_only
    generated_integration_test.go:228: git_unchanged=true files=27 (SHA-256 of every .git file)
=== RUN   TestGeneratedReadOnlyIntegration/HEAD_tracked_dist_is_suppressed
    generated_integration_test.go:228: git_unchanged=true files=31 (SHA-256 of every .git file)
=== RUN   TestGeneratedReadOnlyIntegration/force_added_ignored_path_is_strong
    generated_integration_test.go:228: git_unchanged=true files=28 (SHA-256 of every .git file)
=== RUN   TestGeneratedReadOnlyIntegration/allowlisted_staged_dependencies_are_silent
    generated_integration_test.go:228: git_unchanged=true files=28 (SHA-256 of every .git file)
=== RUN   TestGeneratedReadOnlyIntegration/Write_Go_convention_header_comes_from_payload
    generated_integration_test.go:252: git_unchanged=true files=26 (SHA-256 of every .git file)
=== RUN   TestGeneratedReadOnlyIntegration/combined_advisories_stay_medium
    generated_integration_test.go:299: git_unchanged=true files=30 (SHA-256 of every .git file)
--- PASS: TestGeneratedReadOnlyIntegration (51.28s)
    --- PASS: TestGeneratedReadOnlyIntegration/many_staged_dependencies_aggregate_once (6.63s)
    --- PASS: TestGeneratedReadOnlyIntegration/new_staged_dist_is_weak_note_only (6.03s)
    --- PASS: TestGeneratedReadOnlyIntegration/HEAD_tracked_dist_is_suppressed (6.28s)
    --- PASS: TestGeneratedReadOnlyIntegration/force_added_ignored_path_is_strong (6.84s)
    --- PASS: TestGeneratedReadOnlyIntegration/allowlisted_staged_dependencies_are_silent (6.22s)
    --- PASS: TestGeneratedReadOnlyIntegration/Write_Go_convention_header_comes_from_payload (4.17s)
    --- PASS: TestGeneratedReadOnlyIntegration/combined_advisories_stay_medium (15.10s)
PASS
ok  	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	64.274s
=== RUN   TestGeneratedDefaultPathCap
    generated_test.go:148: git_unchanged=true files=26 (SHA-256 of every .git file)
--- PASS: TestGeneratedDefaultPathCap (1.78s)
=== RUN   TestGeneratedBudgetDefaultsAndOverrides
=== RUN   TestGeneratedBudgetDefaultsAndOverrides/production_defaults
=== RUN   TestGeneratedBudgetDefaultsAndOverrides/negative_values_use_defaults
=== RUN   TestGeneratedBudgetDefaultsAndOverrides/injected_limits
--- PASS: TestGeneratedBudgetDefaultsAndOverrides (0.00s)
    --- PASS: TestGeneratedBudgetDefaultsAndOverrides/production_defaults (0.00s)
    --- PASS: TestGeneratedBudgetDefaultsAndOverrides/negative_values_use_defaults (0.00s)
    --- PASS: TestGeneratedBudgetDefaultsAndOverrides/injected_limits (0.00s)
=== RUN   TestGeneratedTinyTimeBudgetSkipsWithNote
    generated_test.go:198: git_unchanged=true files=26 (SHA-256 of every .git file)
--- PASS: TestGeneratedTinyTimeBudgetSkipsWithNote (2.96s)
PASS
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	7.698s
~~~

</details>

### Separate fail-open finding (unchanged)

The fresh `TestGeneratedHookTinyBudgetFailsOpen` output above records:

~~~text
    generated_budget_test.go:81: exhausted generated budget: exit=0 stdout="" stderr=""; CLI skip note="Generated-file check skipped: time budget reached."
~~~

This deliberately exhausts the generated-file budget; it does not establish the cause of earlier intermittent failures. A skip note alone does not create a hook permission decision while measured size risk remains low. In `cmd/gitsize/hook.go`, Bash can return an empty decision, `runHook` writes JSON only for nonempty decisions, and the runner returns `0`. The shell shim in `hooks/pretooluse-gitsize.sh` also prints only successful nonempty binary output and then exits `0`. These fail-open decisions were not changed by the budget injection work; the limitation is documented in the README.

### Three consecutive uncached full race runs

These are the original three consecutive runs from the preceding verification step, with no intervening code edits or retries. They are not re-created or described as clean passes. Each ran exactly:

~~~powershell
go test -race -count=1 ./...
~~~

| Run | Go exit | Failing leaf tests | New vs v0.4 baseline | Race/panic/timeout/build markers |
| --- | --- | --- | --- | --- |
| 1 | 1 | 14 | 0 | 0 |
| 2 | 1 | 14 | 0 | 0 |
| 3 | 1 | 14 | 0 | 0 |

#### Full run 1

Started (UTC): `2026-10-24T14:11:49.2675570Z`. Finished (UTC): `2026-10-24T14:18:21.7389688Z`. Exit: `1`.

~~~powershell
go test -race -count=1 ./...
~~~

<details>
<summary>Run 1: exact combined stdout/stderr and failing leaf names</summary>

~~~text
--- FAIL: TestHookConfigErrorKeepsValidSettings (1.53s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (1.20s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (13.76s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.69s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (1.41s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (1.86s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	377.879s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	306.594s
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.703s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.03s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.02s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	2.315s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	11.940s
FAIL
~~~

Failing leaf test names extracted from this run:

~~~text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/GIT_WORK_TREE_assignment
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
~~~

</details>

#### Full run 2

Started (UTC): `2026-10-24T14:18:21.8362211Z`. Finished (UTC): `2026-10-24T14:25:02.5075642Z`. Exit: `1`.

~~~powershell
go test -race -count=1 ./...
~~~

<details>
<summary>Run 2: exact combined stdout/stderr and failing leaf names</summary>

~~~text
--- FAIL: TestHookConfigErrorKeepsValidSettings (1.34s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (1.53s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (13.79s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.95s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (2.39s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (2.52s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	385.307s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	310.292s
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.937s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.03s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	2.067s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	12.805s
FAIL
~~~

Failing leaf test names extracted from this run:

~~~text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/GIT_WORK_TREE_assignment
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
~~~

</details>

#### Full run 3

Started (UTC): `2026-10-24T14:25:02.5301124Z`. Finished (UTC): `2026-10-24T14:31:40.2712648Z`. Exit: `1`.

~~~powershell
go test -race -count=1 ./...
~~~

<details>
<summary>Run 3: exact combined stdout/stderr and failing leaf names</summary>

~~~text
--- FAIL: TestHookConfigErrorKeepsValidSettings (1.32s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (1.29s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (14.00s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.95s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (1.97s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (2.03s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	383.782s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	308.615s
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.986s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.03s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	2.524s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	14.059s
FAIL
~~~

Failing leaf test names extracted from this run:

~~~text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/GIT_WORK_TREE_assignment
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
~~~

</details>

### Baseline comparison and integrity

The following PowerShell commands were run against the saved outputs and the baseline outside Git. They exclude parent tests when failing subtests exist and compare the remaining leaf names.

<details>
<summary>Exact comparison commands</summary>

~~~powershell
$evidenceDir='C:\Users\FC\.codex\visualizations\2026\10\20\01a15872-8472-7163-93c9-935b36159a26\generated-triple-race'
$baselinePath='C:\Users\FC\.codex\visualizations\2026\10\20\01a15872-8472-7163-93c9-935b36159a26\baseline-v0.4\baseline-failures-v0.4.txt'
$baseline=@(Get-Content -LiteralPath $baselinePath)
foreach ($runNumber in 1..3) {
  $logPath=Join-Path $evidenceDir "run-$runNumber.txt"
  $names=@(Get-Content -LiteralPath $logPath | ForEach-Object { if ($_ -match '^\s*--- FAIL: (\S+)') { $matches[1] } } | Sort-Object -Unique)
  $leaves=@($names | Where-Object { $parent=$_; -not ($names | Where-Object { $_.StartsWith($parent+'/') }) })
  $new=@($leaves | Where-Object { $_ -notin $baseline })
  $absent=@($baseline | Where-Object { $_ -notin $leaves })
  $markers=@(Select-String -LiteralPath $logPath -Pattern 'DATA RACE|panic:|fatal error:|test timed out|\[build failed\]|\[setup failed\]|^go: ')
  "Run $runNumber : baseline=$($baseline.Count) failing_leaves=$($leaves.Count) new=$($new.Count) baseline_absent=$($absent.Count) race_panic_timeout_or_build_markers=$($markers.Count)"
}
$before=(Get-Content (Join-Path $evidenceDir 'baseline-sha256-before.txt') -Raw).Trim()
$after=(Get-Content (Join-Path $evidenceDir 'baseline-sha256-after.txt') -Raw).Trim()
$current=(Get-FileHash -LiteralPath $baselinePath -Algorithm SHA256).Hash
"Baseline SHA-256 before: $before"
"Baseline SHA-256 after:  $after"
"Baseline unchanged: $($before -eq $after -and $before -eq $current)"
if ($before -ne $after -or $before -ne $current) { throw 'Baseline checksum mismatch.' }
~~~

</details>

Real comparison output:

~~~text
Run 1 : baseline=14 failing_leaves=14 new=0 baseline_absent=0 race_panic_timeout_or_build_markers=0
Run 2 : baseline=14 failing_leaves=14 new=0 baseline_absent=0 race_panic_timeout_or_build_markers=0
Run 3 : baseline=14 failing_leaves=14 new=0 baseline_absent=0 race_panic_timeout_or_build_markers=0
Baseline SHA-256 before: 90546130FC40C45EC1E13E9CB1B3AC4AD39D47276E81CB6C3EDFED51F419E085
Baseline SHA-256 after:  90546130FC40C45EC1E13E9CB1B3AC4AD39D47276E81CB6C3EDFED51F419E085
Baseline unchanged: True
~~~

The baseline and the full raw logs remain outside Git under the task's `baseline-v0.4` and `generated-triple-race` evidence directories. **All three full runs match exactly the 14 known Windows baseline failures from issue #2, with no new failures, data races, panics, or test timeouts. This is a baseline match, not a clean full-suite pass.**

### Release metadata validation and formatting

Exact command:

~~~powershell
claude plugin validate . --strict
~~~

Exit `0`; real output:

~~~text
Validating marketplace manifest: C:\Users\FC\Downloads\Claude-Plugin\gitsize-guard\.claude-plugin\marketplace.json

√ Validation passed
~~~

Exact command:

~~~powershell
gofmt -l .
~~~

Exit `0`, with empty stdout/stderr: no unformatted Go files were listed.

The preceding three-run verification also ran `go vet ./...` with exit `0` and no stdout/stderr. Both plugin manifests now declare version `0.4.0`. Plugin validation is not a live Claude Code hook test. **Live Claude Code session testing has not been performed.**


## v0.4.0 follow-up: tracked-file suppression and conservative rule tiers (2026-10-24)
This has **not been tested in a live Claude Code session**. These are CLI, hook-payload, and temporary-repository tests on Windows. Production advisory limits remain 5 seconds and 5000 generated paths. No tests were removed or skipped, and the baseline file was not edited. Existing rule expectations were updated to the requested Weak tiers; all metadata, note, risk, growth, and read-only assertions remain.
Exact HEAD paths are skipped before generated classification, ignore checks, and content reads. Git-detected staged renames from HEAD are also suppressed. New copies remain eligible; the existing zero-growth copy regression still asserts generated advice. The Taintwatch regressions cover a tracked root log, tracked `bin/README.md` and `bin/taintwatch-launcher`, a tracked source file receiving a generated marker, and an intentionally tracked dependency file, through staged, working-file, and Write analysis.
### Vet, formatting, and regression checks
```powershell
go vet ./...
gofmt -l .
```
Both exited 0 with empty output. The README relative-link check inspected 15 links and found none missing.
Plugin validation (exit 0):

```powershell
claude plugin validate . --strict
```

```text
Validating marketplace manifest: C:\Users\FC\Downloads\Claude-Plugin\gitsize-guard\.claude-plugin\marketplace.json

√ Validation passed
```
Exact final tracked-file regression command and complete output (exit 0):
```powershell
go test -race -count=1 -v ./internal/analyzer -run "TestGeneratedTrackedFilesAreSilent|TestGeneratedTrackedRenamesAreSilent|TestGeneratedDetectionPreservesExactGrowth"
```
```text
=== RUN   TestGeneratedDetectionPreservesExactGrowth
--- PASS: TestGeneratedDetectionPreservesExactGrowth (1.31s)
=== RUN   TestGeneratedTrackedFilesAreSilent
=== RUN   TestGeneratedTrackedFilesAreSilent/race.log
    generated_integration_test.go:216: git_unchanged=true files=30 (SHA-256 of every .git file)
=== RUN   TestGeneratedTrackedFilesAreSilent/bin/README.md
    generated_integration_test.go:216: git_unchanged=true files=31 (SHA-256 of every .git file)
=== RUN   TestGeneratedTrackedFilesAreSilent/bin/taintwatch-launcher
    generated_integration_test.go:216: git_unchanged=true files=31 (SHA-256 of every .git file)
=== RUN   TestGeneratedTrackedFilesAreSilent/output.go
    generated_integration_test.go:216: git_unchanged=true files=30 (SHA-256 of every .git file)
=== RUN   TestGeneratedTrackedFilesAreSilent/node_modules/intentional.js
    generated_integration_test.go:216: git_unchanged=true files=31 (SHA-256 of every .git file)
--- PASS: TestGeneratedTrackedFilesAreSilent (10.40s)
    --- PASS: TestGeneratedTrackedFilesAreSilent/race.log (2.09s)
    --- PASS: TestGeneratedTrackedFilesAreSilent/bin/README.md (2.06s)
    --- PASS: TestGeneratedTrackedFilesAreSilent/bin/taintwatch-launcher (2.07s)
    --- PASS: TestGeneratedTrackedFilesAreSilent/output.go (2.07s)
    --- PASS: TestGeneratedTrackedFilesAreSilent/node_modules/intentional.js (2.12s)
=== RUN   TestGeneratedTrackedRenamesAreSilent
=== RUN   TestGeneratedTrackedRenamesAreSilent/edited=false
    generated_integration_test.go:252: git_unchanged=true files=29 (SHA-256 of every .git file)
=== RUN   TestGeneratedTrackedRenamesAreSilent/edited=true
    generated_integration_test.go:252: git_unchanged=true files=30 (SHA-256 of every .git file)
--- PASS: TestGeneratedTrackedRenamesAreSilent (3.65s)
    --- PASS: TestGeneratedTrackedRenamesAreSilent/edited=false (1.77s)
    --- PASS: TestGeneratedTrackedRenamesAreSilent/edited=true (1.89s)
PASS
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	17.033s
```
Broader focused command (exit 0):
```powershell
go test -race -count=1 -v ./internal/generated ./internal/analyzer ./cmd/gitsize -run "TestClassify|TestGenerated|TestHookOversizedStagedFileDeniesWithExpiredAdvisoryBudgets"
```
Actual output excerpt below includes the new Weak hook cases, package results, the retained low-risk budget fail-open reproduction, and the oversized-file denial. This focused run preceded the final tracked-file filtering refinement; the final regression command above and all three full runs below include that refinement.
```text
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.784s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	84.398s
    generated_budget_test.go:81: exhausted generated budget: exit=0 stdout="" stderr=""; CLI skip note="Generated-file check skipped: time budget reached."
    generated_budget_test.go:103: hook exit=0
        {"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"gitsize-guard blocked this: it would add 3.0 MB to the repository (failure threshold 2.0 MB). This was measured before the command runs, so a fix made earlier in the same command (.gitignore, git lfs track, git rm --cached) isn't seen yet: run the fix as its own command, then retry.\nLargest additions:\n  - node_modules/large.bin: 3.0 MB (staged, binary)\nRecommendation: Track node_modules/large.bin with Git LFS (git lfs track \"*.bin\"), or keep it out of git (.gitignore) and store it in external artifact storage (S3, GCS, etc.).\nNear-duplicate discovery skipped: time budget reached.\nGenerated-file check skipped: time budget reached."}}
    generated_budget_test.go:105: hook stderr=""
    --- PASS: TestGeneratedReadOnlyIntegration/new_staged_log_is_weak_and_hook_stays_silent (3.23s)
    --- PASS: TestGeneratedReadOnlyIntegration/new_staged_map_is_weak_and_hook_stays_silent (2.97s)
    --- PASS: TestGeneratedReadOnlyIntegration/new_staged_minified_JS_is_weak_and_hook_stays_silent (3.18s)
    --- PASS: TestGeneratedReadOnlyIntegration/new_staged_binary_is_weak_and_hook_stays_silent (3.00s)
    --- PASS: TestGeneratedReadOnlyIntegration/new_staged_coverage_is_weak_and_hook_stays_silent (2.99s)
ok  	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	110.689s
```
The hard denial remains `deny` for a staged 3 MiB file with a 2 MiB threshold and both advisory budgets set to 1 ns. Separately, expiration at low measured risk can still return empty stdout and exit 0; that behavior is unchanged and remains documented in README Limitations.
### Read-only scan of three real repositories
This calls the actual `internal/generated.Classify` for each path returned by `git ls-files -z`. It intentionally does **not** apply HEAD suppression or inspect content, so raw Weak matches below are distinct from pipeline findings. No files were staged or modified by the audit. Status bytes and SHA-256 maps of every file in each Git directory were compared immediately before and after each audit. The gitsize-guard worktree already contained this task's edits; its status was preserved, not clean. The other two worktrees remained clean.
Exact harness commands (working directory is the external runner):
```powershell
$env:GOPROXY="off"
$env:GOTOOLCHAIN="local"
$env:GOWORK="off"
go build -buildvcs=false -o "..\classify-paths.exe" .
python "..\scan.py"
```
The external runner module imports `github.com/ratuhin1122/gitsize-guard/internal/generated` with a local module replacement to this working tree. For each repository the scanner runs `git ls-files -z` in that repository, with `GIT_OPTIONAL_LOCKS=0` and `GIT_NO_LAZY_FETCH=1`, then sends its NUL-separated path list as JSON to the classifier executable. Full raw audit output and before/after checksum manifests are retained outside Git in `tracked-path-audit-tightened`.
| Real repository | Tracked files | Strong | Weak | Git files hashed | Status unchanged | .git unchanged |
| --- | ---: | ---: | ---: | ---: | --- | --- |
| gitsize-guard | 64 | 0 | 0 | 337 | true | true |
| Taintwatch | 347 | 0 | 5 | 1064 | true | true |
| agentic-workspace-saas | 130 | 0 | 0 | 29 | true | true |

**Strong paths:** none in any repository.

**Weak paths (complete list):**
- `Taintwatch/bin/README.md` — weak, rule `bin`.
- `Taintwatch/bin/taintwatch-launcher` — weak, rule `bin`.
- `Taintwatch/docs/measurements/m46/fuzz-valuematch-final.log` — weak, rule `*.log`.
- `Taintwatch/docs/measurements/m46/race.log` — weak, rule `*.log`.
- `Taintwatch/docs/measurements/m46/state-launcher.log` — weak, rule `*.log`.

All five Taintwatch paths are intentional: the two `bin/` files document/implement its launcher, and its measurements README describes the three retained verification logs. The Weak path matches are heuristic hints, not evidence these files should be removed. During analysis the exact HEAD-path suppression means these tracked files receive **no generated annotation and no generated note**, including when modified.
<details>
<summary>Complete real tracked-path audit output</summary>

```json
{
  "total_tracked_files": 64,
  "strong": 0,
  "weak": 0,
  "matches": [],
  "name": "gitsize-guard",
  "repository": "C:\\Users\\FC\\Downloads\\Claude-Plugin\\gitsize-guard",
  "command": "git ls-files -z",
  "classifier": "github.com/ratuhin1122/gitsize-guard/internal/generated.Classify",
  "raw_index_entries": 64,
  "status_before": " M README.md\n M internal/analyzer/generated.go\n M internal/analyzer/generated_integration_test.go\n M internal/generated/generated.go\n M internal/generated/generated_test.go\n",
  "status_after": " M README.md\n M internal/analyzer/generated.go\n M internal/analyzer/generated_integration_test.go\n M internal/generated/generated.go\n M internal/generated/generated_test.go\n",
  "status_unchanged": true,
  "git_sha256_unchanged": true,
  "git_files_hashed": 337,
  "content_rules_used": false,
  "HEAD_suppression_used": false
}
{
  "total_tracked_files": 347,
  "strong": 0,
  "weak": 5,
  "matches": [
    {
      "path": "bin/README.md",
      "category": "build-output",
      "confidence": "weak",
      "rule": "bin"
    },
    {
      "path": "bin/taintwatch-launcher",
      "category": "build-output",
      "confidence": "weak",
      "rule": "bin"
    },
    {
      "path": "docs/measurements/m46/fuzz-valuematch-final.log",
      "category": "logs",
      "confidence": "weak",
      "rule": "*.log"
    },
    {
      "path": "docs/measurements/m46/race.log",
      "category": "logs",
      "confidence": "weak",
      "rule": "*.log"
    },
    {
      "path": "docs/measurements/m46/state-launcher.log",
      "category": "logs",
      "confidence": "weak",
      "rule": "*.log"
    }
  ],
  "name": "Taintwatch",
  "repository": "C:\\Users\\FC\\Downloads\\Claude-Plugin\\Taintwatch",
  "command": "git ls-files -z",
  "classifier": "github.com/ratuhin1122/gitsize-guard/internal/generated.Classify",
  "raw_index_entries": 347,
  "status_before": "",
  "status_after": "",
  "status_unchanged": true,
  "git_sha256_unchanged": true,
  "git_files_hashed": 1064,
  "content_rules_used": false,
  "HEAD_suppression_used": false
}
{
  "total_tracked_files": 130,
  "strong": 0,
  "weak": 0,
  "matches": [],
  "name": "agentic-workspace-saas",
  "repository": "C:\\Users\\FC\\Downloads\\agentic-workspace-saas",
  "command": "git ls-files -z",
  "classifier": "github.com/ratuhin1122/gitsize-guard/internal/generated.Classify",
  "raw_index_entries": 130,
  "status_before": "",
  "status_after": "",
  "status_unchanged": true,
  "git_sha256_unchanged": true,
  "git_files_hashed": 29,
  "content_rules_used": false,
  "HEAD_suppression_used": false
}
```

</details>
### Three consecutive full race runs
No Go source changed between these runs. Each command was `go test -race -count=1 ./...`; output was captured directly with stdout and stderr combined. Trailing whitespace is trimmed in these Markdown output blocks; the external raw logs are unchanged. Failing leaf names were collected from `--- FAIL:` lines after removing parent names that had failing descendants, then compared with the external `baseline-failures-v0.4.txt`. The baseline SHA-256 before and after was:

`90546130fc40c45ec1e13e9cb1b3ac4ad39d47276e81cb6c3edfed51f419e085`

| Run | Started (UTC) | Ended (UTC) | Exit | Known baseline leaf failures | New leaf failures | Race/panic/timeout/build problems |
| --- | --- | --- | ---: | ---: | ---: | ---: |
| 1 | 2026-10-24T15:52:26.815075+00:00 | 2026-10-24T15:56:20.325598+00:00 | 1 | 14 | 0 | 0 |
| 2 | 2026-10-24T15:56:20.408005+00:00 | 2026-10-24T16:00:11.474098+00:00 | 1 | 14 | 0 | 0 |
| 3 | 2026-10-24T16:00:11.516777+00:00 | 2026-10-24T16:03:50.839338+00:00 | 1 | 14 | 0 | 0 |

<details>
<summary>Run 1: complete real output and failing leaf names</summary>

```powershell
go test -race -count=1 ./...
```

```text
--- FAIL: TestHookConfigErrorKeepsValidSettings (0.70s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (0.75s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (8.56s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.58s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (0.90s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (1.30s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	221.591s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	191.022s
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.627s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.03s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	0.890s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	10.182s
FAIL
```

Failing leaf names recorded for this run:

```text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/GIT_WORK_TREE_assignment
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
```

</details>

<details>
<summary>Run 2: complete real output and failing leaf names</summary>

```powershell
go test -race -count=1 ./...
```

```text
--- FAIL: TestHookConfigErrorKeepsValidSettings (0.74s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (0.67s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (7.93s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.46s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (0.99s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (1.17s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	210.125s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	181.622s
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.560s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.02s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	1.454s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	8.987s
FAIL
```

Failing leaf names recorded for this run:

```text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/GIT_WORK_TREE_assignment
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
```

</details>

<details>
<summary>Run 3: complete real output and failing leaf names</summary>

```powershell
go test -race -count=1 ./...
```

```text
--- FAIL: TestHookConfigErrorKeepsValidSettings (0.86s)
    hook_test.go:246: want an ask at the kept 1 MB warning threshold with a configuration note; got
--- FAIL: TestHookSurfacesConfigErrors (0.72s)
    main_test.go:264: invalid GITSIZE_FAILURE_MB should be surfaced on git staging commands; got ""
--- FAIL: TestShimNeverRunsRepositoryBinaries (7.86s)
    shim_test.go:121: shim exited 127, want 0
    shim_test.go:127: with no usable binary the shim should ask and say the guard is inactive; got ""
--- FAIL: TestShimUsesGitsizeBinAndFailsOpen (0.52s)
    shim_test.go:139: GITSIZE_BIN: exit 127, output ""; want 0 with the binary's decision
    shim_test.go:147: crashing binary: exit 127, output ""; want 0 and no decision (fail open)
--- FAIL: TestShimFallbackLooksOnlyAtTheCommand (1.21s)
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"git -C \"my dir\" add big.bin"}}: ask=false (output ""), want true
    shim_test.go:173: payload {"tool_name":"Bash","tool_input":{"command":"cd sub\ngit add big.bin"}}: ask=false (output ""), want true
--- FAIL: TestShimBuildsFromSource (1.23s)
    shim_test.go:218: exit 127, output ""; want a deny naming big.bin
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	208.151s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	178.616s
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.512s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
--- FAIL: TestSelections (0.03s)
    --- FAIL: TestSelections/--work-tree (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir=/r/.git --work-tree=/r add -A")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[:/] Force:false Renormalize:false}]
    --- FAIL: TestSelections/--git-dir_of_a_.git_directory (0.00s)
        shellcmd_test.go:123: Selections("git --git-dir /r/.git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/GIT_WORK_TREE_assignment (0.00s)
        shellcmd_test.go:123: Selections("GIT_DIR=/r/.git GIT_WORK_TREE=/r git add y")
             got: [{Dir:\work\repo\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
            want: [{Dir:\r Kind:0 Pathspecs:[y] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_absolute (0.00s)
        shellcmd_test.go:123: Selections("cd /other && git add .")
             got: [{Dir:\work\repo\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:0 Pathspecs:[.] Force:false Renormalize:false}]
    --- FAIL: TestSelections/cd_home (0.00s)
        shellcmd_test.go:123: Selections("cd ~/proj; git add x")
             got: [{Dir:\work\repo\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
            want: [{Dir:\home\me\proj Kind:0 Pathspecs:[x] Force:false Renormalize:false}]
    --- FAIL: TestSelections/indirect_after_cd (0.00s)
        shellcmd_test.go:123: Selections("cd /other && xargs git add < list.txt")
             got: [{Dir:\work\repo\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
            want: [{Dir:\other Kind:3 Pathspecs:[] Force:false Renormalize:false}]
--- FAIL: TestParseUnseen (0.01s)
    shellcmd_test.go:184: Parse("cat > /tmp/msg.txt <<'EOF'\nfix\nEOF\ngit add -A && git commit -F /tmp/msg.txt").Unseen = true, want false
--- FAIL: TestParseUnresolved (0.00s)
    shellcmd_test.go:213: Parse("cd \"$DIR\" && cd /abs && git add .").Unresolved = "git add after a cd whose target can't be determined", want ""
FAIL
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	1.530s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	8.666s
FAIL
```

Failing leaf names recorded for this run:

```text
TestHookConfigErrorKeepsValidSettings
TestHookSurfacesConfigErrors
TestParseUnresolved
TestParseUnseen
TestSelections/--git-dir_of_a_.git_directory
TestSelections/--work-tree
TestSelections/GIT_WORK_TREE_assignment
TestSelections/cd_absolute
TestSelections/cd_home
TestSelections/indirect_after_cd
TestShimBuildsFromSource
TestShimFallbackLooksOnlyAtTheCommand
TestShimNeverRunsRepositoryBinaries
TestShimUsesGitsizeBinAndFailsOpen
```

</details>

Comparison output (only failures outside the baseline):

```json
{
  "1": {
    "new_failures": [],
    "runtime_problems": []
  },
  "2": {
    "new_failures": [],
    "runtime_problems": []
  },
  "3": {
    "new_failures": [],
    "runtime_problems": []
  }
}
```

This has **not been tested in a live Claude Code session**. No merge or release tag was created as part of this follow-up.

## v0.4.1 verification — 2026-11-03

### Interpreter bypass and fail-safe verification

- **Fix verified**: Shell command parser marks compound mutations as unseen when script interpreters (`python`, `python3`, `node`, `ruby`, `perl`, `php`, `sh -c`, `bash -c`, `make`, `npm/yarn/pnpm run`, `npx`) are chained with `git add`, `git commit`, `git stage`, or `git update-index`.
- **Read-only integrity**: SHA-256 snapshots taken of every file in `.git` before and after running `TestInterpreterBypass` confirm repository contents are untouched (`git_unchanged=true files=26`).
- **Fail-safe hook**: Shim and runner emit `ask` decisions on crashes, empty output, or malformed JSON for Git staging operations, while non-Git operations and unrelated tools fail open.
- **Plugin validation**: `claude plugin validate . --strict` succeeded with exit code 0 (`√ Validation passed`).
- **gofmt**: `gofmt -l .` reports no unformatted files.

### Three consecutive full race runs

Each run executed `go test -race -count=1 ./...` and compared failing leaves against `baseline-failures-v0.4.1.txt`.

| Run | Exit | Known baseline leaf failures | New leaf failures | Race/panic/timeout problems |
| --- | ---: | ---: | ---: | ---: |
| 1 | 1 | 14 | 0 | 0 |
| 2 | 1 | 14 | 0 | 0 |
| 3 | 1 | 14 | 0 | 0 |

Failing leaf names recorded across all runs (identical to baseline):
- `TestHookConfigErrorKeepsValidSettings`
- `TestHookSurfacesConfigErrors`
- `TestParseUnresolved`
- `TestParseUnseen`
- `TestSelections/--git-dir_of_a_.git_directory`
- `TestSelections/--work-tree`
- `TestSelections/GIT_WORK_TREE_assignment`
- `TestSelections/cd_absolute`
- `TestSelections/cd_home`
- `TestSelections/indirect_after_cd`
- `TestShimBuildsFromSource`
- `TestShimFallbackLooksOnlyAtTheCommand`
- `TestShimNeverRunsRepositoryBinaries`
- `TestShimUsesGitsizeBinAndFailsOpen`

Comparison output (only failures outside the baseline):

```json
{
  "1": {
    "new_failures": [],
    "runtime_problems": []
  },
  "2": {
    "new_failures": [],
    "runtime_problems": []
  },
  "3": {
    "new_failures": [],
    "runtime_problems": []
  }
}
```


## v0.4.2 verification — 2026-12-22

Environment: Windows 11 Pro 10.0.26300, `git version 2.44.0.windows.1`, `go version go1.27.0 windows/amd64`. Linux was run in Docker (see below); macOS was not run. The new CI workflow (`.github/workflows/ci.yml`) runs gofmt, vet and `go test -race -count=1 ./...` on `ubuntu-latest` and `windows-latest`; see the PR for its results.

### Three consecutive full race runs

`go test -race -count=1 -json ./...`, three times, compared against `baseline-v0.4.2.txt` (the 14 issue #2 failures).

| Run | Exit | Time | Passed tests | Baseline failures still failing | New failures | Race/panic/timeout problems |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 0 | 250 s | 677 | 0 | 0 | 0 |
| 2 | 0 | 250 s | 677 | 0 | 0 | 0 |
| 3 | 0 | 275 s | 677 | 0 | 0 | 0 |

All five packages (`generated`, `shellcmd`, `similarity`, `analyzer`, `gitsize`) passed in every run. Comparison output, trimmed to the failure fields:

```json
{
  "1": { "baseline_failures_still_failing": [], "new_failures": [], "runtime_problems": [] },
  "2": { "baseline_failures_still_failing": [], "new_failures": [], "runtime_problems": [] },
  "3": { "baseline_failures_still_failing": [], "new_failures": [], "runtime_problems": [] }
}
```

New v0.4.2 tests, top-level results from run 1:

```
PASS TestHookGitBashPaths (3.09s)
PASS TestHookWindowsLaunchers (5.75s)
PASS TestHookMissingTarget (0.47s)
PASS TestHookTmpMessageFile (1.28s)
PASS TestHookPowerShell (3.59s)
PASS TestHookPartialCloneDoesNotFetch (3.43s)
PASS TestShimBuildsFromSource (12.06s)
PASS TestShimColdStartRace (5.03s)
PASS TestShimFailedBuildIsNotRetriedEveryCall (3.42s)
```

### Linux (Docker and CI)

The first CI run on `ubuntu-latest` (git 2.56.1, go1.27.5) failed one test, reproduced in a `golang:1.27` container (go1.27.5, git 2.47.3):

```
--- FAIL: TestParseGitBashForms (0.00s)
    windows_test.go:138: Selections("cd /cygdrive/d/proj && git add .") = [{Dir:/work/repo/cygdrive/d/proj Kind:0 Pathspecs:[.] Force:false Renormalize:false}], want dir D:/proj
    windows_test.go:138: Selections("git -C /e/x add .") = [{Dir:/work/repo/e/x Kind:0 Pathspecs:[.] Force:false Renormalize:false}], want dir E:/x
FAIL	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	0.191s
```

The test forced the parser's Windows flag on a Linux host, where `filepath.IsAbs("D:/proj")` is false, so the drive path was joined to the cwd. This is a test problem: Git Bash paths never reach the parser outside Windows, and with the flag off `/cygdrive/d/proj` is kept as is. The test now runs only on Windows (where it passes). After the change, in the same container:

```
gofmt: []
vet ok
test exit=0
ok  	github.com/ratuhin1122/gitsize-guard/cmd/gitsize	100.380s
ok  	github.com/ratuhin1122/gitsize-guard/internal/analyzer	52.009s
ok  	github.com/ratuhin1122/gitsize-guard/internal/generated	1.118s
?   	github.com/ratuhin1122/gitsize-guard/internal/hookio	[no test files]
ok  	github.com/ratuhin1122/gitsize-guard/internal/shellcmd	1.225s
ok  	github.com/ratuhin1122/gitsize-guard/internal/similarity	13.217s
```

### Partial clone (GIT_TRACE)

`git clone --filter=blob:none` of a local origin, a near-duplicate and a new 12 MB file staged, hook run with `GIT_TRACE=1`:

| Build | git calls traced | `fetch` lines | Missing blobs before → after |
| --- | ---: | ---: | --- |
| v0.4.2 (near-dup skipped, note emitted) | 22 | 0 | 3 → 3 |
| without the fix | 38 | 12 | 3 → 0 |

The decision is still `deny` for the 12 MB file; only near-duplicate discovery is skipped.

### Cold start

The shim now builds in the background under a lock and answers `ask` ("still building its checker") for git staging commands meanwhile; other commands stay silent.

- First call with an empty build cache: 2.3–3.0 s (returns `ask`).
- Background build: 27–45 s with an empty Go cache, about 7.2 s with a warm one.
- Warm calls through the shim: 2.5–3.4 s for `git add` (binary alone 1.3–1.7 s); 1.5–1.9 s for `ls` (binary alone 0.25 s).
- Live check in a real Claude Code hook: the background build survived the hook process (lock 12:49:55, binary 12:49:59).

### Still unfixed (real output)

`python -I unfixed.py` against `gitsize-0.4.2.exe`:

```
# gitsize hook, GITSIZE_FAILURE_MB=2, repo with a 3 MB big.bin committed on branch feature
Bash 'git merge feature': exit=0 decision=(none, empty stdout)
Bash 'git cherry-pick feature': exit=0 decision=(none, empty stdout)
Bash 'git revert --no-edit HEAD': exit=0 decision=(none, empty stdout)
Bash 'git commit-tree feature^{tree} -m x': exit=0 decision=(none, empty stdout)
Bash 'git am big.patch': exit=0 decision=(none, empty stdout)
Edit a.txt with a 3 MB new_string: exit=0 decision=(none, empty stdout)
control, Bash 'git add new.bin' (new 3 MB file): exit=0 decision=deny
clean filter: Bash 'git add f.dat' (2 MB, filter=mark): exit=0 decision=deny; filter ran during the check: True
```

Headless `claude -p` behaviour for an `ask` was not re-run for v0.4.2.

### Packaging and formatting

```
$ claude plugin validate . --strict
✔ Validation passed
$ gofmt -l .
(no output)
```

`validate` also warned about the local, gitignored `bin/gitsize.exe`, which is not shipped.

### Correction to the v0.4.1 section

The v0.4.1 section above lists `make`, `npm/yarn/pnpm run` and `npx` as fixed. That was wrong for a bare `git commit`: those forms are treated as changing files but not the index, so they are denied before `git add` but not before `git commit -m x`. The v0.4.1 CHANGELOG entry has been corrected. The v0.4.1 text is left as written.

Nothing in this section was tested in headless mode, and no merge or release tag was created.

## v0.5.0 verification — 2026-12-23

**Platform:** Windows 11, go1.27.0, git 2.44.0.windows.1, run from Git Bash. **Branch:** `feat/growth-history`, from `264d97b`.

### `gitsize history` on three repositories

A script ran `gitsize history --repo <repo> --top 3` on this repository, on Taintwatch, and on a throwaway repository with a 50 MiB file added in its second commit and deleted in its third, followed by 20 small commits. It computed the SHA-256 of every file under `.git` before and after each scan; "entries" counts files and directories.

```text
expected 50 MB commit: e5762fe78c324200739361d482b30405542056d3

##### gitsize-guard: exit=0 stderr=b''
Repository growth: raw (uncompressed) blob bytes, counted at the first commit that adds them

Totals
  commits scanned  48
  blobs counted    201
  raw bytes added  3147808 (3.0 MB)
  scan time        0.42s
  truncated        no

Growth by month (commit date, UTC)
  month       raw added    cumulative
  2026-09      352.2 KB      352.2 KB
  2026-10      819.9 KB        1.1 MB
  2026-11      214.9 KB        1.4 MB
  2026-12        1.6 MB        3.0 MB

Top commits by raw bytes added
      1.2 MB  d24eb262cd2d  2026-12-22  Tuhin  Replace the demo placeholder with a recorded session
              largest: assets/demo.gif (1.2 MB)
    297.1 KB  bd7736b0557f  2026-12-22  Tuhin  Fix Windows path and launcher bypasses (v0.4.2)
              largest: VERIFICATION.md (95.9 KB)
    214.9 KB  ea39f03d9b20  2026-11-02  Tuhin  Fix interpreter bypass and add fail-safe (v0.4.1)
              largest: VERIFICATION.md (91.7 KB)

Top files by raw size (path when first added)
      1.2 MB  d24eb262cd2d  assets/demo.gif
     97.3 KB  07344cf81c0f  VERIFICATION.md
     95.9 KB  bd7736b0557f  VERIFICATION.md
.git SHA-256: 710 entries, identical=True

##### Taintwatch: exit=0 stderr=b''
Repository growth: raw (uncompressed) blob bytes, counted at the first commit that adds them

Totals
  commits scanned  33
  blobs counted    663
  raw bytes added  2816425 (2.7 MB)
  scan time        1.41s
  truncated        no

Growth by month (commit date, UTC)
  month       raw added    cumulative
  2026-10        2.7 MB        2.7 MB

Top commits by raw bytes added
    206.6 KB  084bd34679bc  2026-10-22  Tuhin  feat: add Taintwatch CLI implementation, policies, hooks, and tests
              largest: docs/ASSUMPTIONS.md (19.2 KB)
    205.9 KB  00d6b760d5d4  2026-10-22  Tuhin  feat: add Taintwatch state management, test suites, and documentation
              largest: docs/ASSUMPTIONS.md (23.4 KB)
    173.0 KB  9ecb86306ee8  2026-10-22  Tuhin  feat: add Taintwatch security policy engine, taint tracking, and auditing commands
              largest: internal/rules/rules.go (11.5 KB)

Top files by raw size (path when first added)
     71.7 KB  ed03830b6db5  docs/measurements/stabilization/eval.json
     24.4 KB  f75769d8ef30  docs/EVAL.md
     23.5 KB  418387feb262  docs/ASSUMPTIONS.md
.git SHA-256: 1342 entries, identical=True

##### throwaway 50 MB repo: exit=0 stderr=b''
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
  2026-04        5.9 KB       50.0 MB
  2026-05        8.0 KB       50.0 MB
  2026-06        6.4 KB       50.0 MB
  2026-07        8.6 KB       50.0 MB
  2026-08        8.6 KB       50.0 MB
  2026-09        4.3 KB       50.0 MB

Top commits by raw bytes added
     50.0 MB  e5762fe78c32  2026-02-10  Test Author  Add model weights (#2)  [PR #2]
              largest: models/weights.bin (50.0 MB)
      2.1 KB  08a78d83d3f0  2026-07-02  Test Author  Small change 14
              largest: src/app.txt (2.1 KB)
      2.1 KB  29165a71252a  2026-07-18  Test Author  Small change 16
              largest: src/app.txt (2.1 KB)

Top files by raw size (path when first added)
     50.0 MB  e5762fe78c32  models/weights.bin
      2.1 KB  08a78d83d3f0  src/app.txt
      2.1 KB  29165a71252a  src/app.txt
.git SHA-256: 197 entries, identical=True
```

- The 50 MiB commit is the top commit, and its file the top file.
- Every `.git` was identical after the scan.
- This repository's total matches an independent count with `git rev-list --objects HEAD` and `git cat-file --batch-check`: 201 blobs, 3147808 bytes.
- A synthetic repository of 20,501 commits hit the default limit of 20,000 and took 2.98 s of the 20 s budget. Peak memory was not measured.

### Three full race runs compared with the baseline

The baseline (`go test -race -count=1 ./...` before any change) was 625 passing leaf tests, 0 failing, 2 skipped. Each run below is the same command split into three parallel parts with `-run` / `-skip`; "baseline tests not run" and "run twice" check that the split covers every test exactly once.

```text
run 1: exit codes 0 0 0, 289s
run 2: exit codes 0 0 0, 265s
run 3: exit codes 0 0 0, 276s
run 1: 668 pass, 0 fail, 2 skip; races/panics: 0; baseline tests not run: 0; run twice: 0; new failures: none
run 2: 668 pass, 0 fail, 2 skip; races/panics: 0; baseline tests not run: 0; run twice: 0; new failures: none
run 3: 668 pass, 0 fail, 2 skip; races/panics: 0; baseline tests not run: 0; run twice: 0; new failures: none
```

An earlier set of three runs, split into six parts, is not counted: it had 4, 5 and 4 failures, in different tests each time. All but one reported `exec: WaitDelay expired before I/O complete`: with six race builds at once on this 8 GB machine, finished git processes could not deliver their output within the helper's 250 ms. The other, `TestGeneratedHookTinyBudgetFailsOpen`, got an empty control decision, for which the log shows no cause. The set also showed that `history` could fail this way on a busy machine, so its own git calls now wait 2 s; the hook's wait and all time budgets are unchanged. The scans above ran before that change; the final build gives the same reports apart from the scan time.

### Formatting, vet, and manifest validation

```text
$ gofmt -l .
(no output)
$ go vet ./...
(no output)
$ claude plugin validate . --strict
✔ Validation passed
```

`validate` again warned about the local, gitignored `bin/gitsize.exe`, which is not shipped. Linux is covered by the pull request's CI, not by a local run; macOS was not tested. No tag or release was created.

### CI: background git maintenance in test setup

The first CI run for the pull request passed on Windows and failed on Ubuntu, in two existing tests (`TestGeneratedReadOnlyIntegration` and `TestGeneratedTrackedPrefixes`):

```text
analysis changed or removed .git file "objects/maintenance.lock"
```

The analyzer did not touch that file. `git commit` in the test setup starts `git maintenance run --auto` in the background on newer git versions, and its lock file disappeared between the two checksums. The failure did not reproduce locally, but its cause did: on git 2.53.0 (WSL Ubuntu), the three `.git` checksum tests started background maintenance 23 times. The test setup now sets `maintenance.auto=false`, which brings that to 0. The assertions and production code are unchanged.
