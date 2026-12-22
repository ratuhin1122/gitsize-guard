#!/usr/bin/env bash
# ==============================================================================
# Claude Code PreToolUse Hook - gitsize-guard
#
# A thin shim around `gitsize hook`, which reads the hook payload on stdin and
# prints a permission decision ("deny" or "ask"), or nothing.
#
# Nothing here runs code from the repository being worked on:
#   - PATH is reduced to its absolute entries first, so a relative entry such
#     as ./node_modules/.bin can't supply the tools this script (or gitsize's
#     git calls) run.
#   - The gitsize binary comes only from $GITSIZE_BIN (absolute paths only), a
#     build of this checkout's own source cached in $CLAUDE_PLUGIN_DATA (or
#     ~/.cache/gitsize-guard), or an absolute PATH entry.
# The build is offline (GOPROXY=off, GOTOOLCHAIN=local), ignores the user's Go
# environment and workspace, and is redone when this checkout's source
# content changes. It runs in the background so it can't outlast the hook
# timeout; until the first build finishes, git staging commands get an "ask".
#
# If the binary crashes, times out, or cannot be found or built, git staging
# commands get an "ask" decision rather than silently passing. Other commands
# and tools fail open.
# ==============================================================================

set -u

# Drive-letter paths (C:/...) are absolute only on Windows shells.
case "${OSTYPE:-}" in
  msys* | cygwin* | win*) WINDOWS=1 EXE=".exe" ;;
  *) WINDOWS="" EXE="" ;;
esac
is_abs() {
  case "$1" in
    /*) return 0 ;;
    [A-Za-z]:[/\\]*) [ -n "$WINDOWS" ] ;;
    *) return 1 ;;
  esac
}

_rest="${PATH-}:"
_safe=""
while [ -n "$_rest" ]; do
  _entry="${_rest%%:*}"
  _rest="${_rest#*:}"
  if is_abs "$_entry"; then
    _safe="${_safe:+$_safe:}$_entry"
  fi
done
PATH="${_safe:-/usr/bin:/bin}"
export PATH
hash -r
unset _rest _safe _entry

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)" || exit 0

# First absolute candidate; relative values (e.g. an unexpanded "~/.cache")
# would resolve inside the working repository.
CACHE=""
for _c in "${CLAUDE_PLUGIN_DATA:-}" "${XDG_CACHE_HOME:+$XDG_CACHE_HOME/gitsize-guard}" "${HOME:+$HOME/.cache/gitsize-guard}"; do
  if is_abs "$_c"; then
    CACHE="$_c"
    break
  fi
done
unset _c

PAYLOAD="$(cat)"

# Build $ROOT into $1 (the binary) and record stamp $2 next to it. Offline,
# with the user's Go environment ignored. Exit status 3 means the build itself
# failed (not merely that the result could not be moved into place).
build_now() {
  local bin="$1" stamp="$2" dir tmp
  dir="$(dirname "$bin")"
  tmp="$dir/.gitsize.$$$EXE"
  if ! (
    cd "$ROOT" &&
      unset GOOS GOARCH GOAMD64 GOARM GOARM64 GO386 GOEXPERIMENT GOFLAGS GOROOT GOTMPDIR &&
      if ! is_abs "${GOCACHE:-}"; then
        if [ -z "${HOME:-}" ] && [ -z "${XDG_CACHE_HOME:-}" ]; then
          GOCACHE="$CACHE/go-build" && export GOCACHE
        else
          unset GOCACHE
        fi
      fi &&
      GOENV=off GOWORK=off GO111MODULE=on GOTOOLCHAIN=local GOPROXY=off CGO_ENABLED=0 \
        go build -trimpath -buildvcs=false -o "$tmp" ./cmd/gitsize
  ) >/dev/null 2>&1 || ! "$tmp" help >/dev/null 2>&1; then
    rm -f "$tmp"
    return 3
  fi
  if mv -f "$tmp" "$bin"; then
    printf '%s\n' "$stamp" >"$dir/stamp"
    rm -f "$dir/failed"
    return 0
  fi
  rm -f "$tmp" # e.g. the old binary is in use on Windows; retried next call
  return 1
}

# Start build_now in the background unless one is already running (the lock
# directory is created atomically, so of two racing hook calls only one
# builds). A lock older than 10 minutes is left over from a killed build.
start_build() {
  local bin="$1" stamp="$2" dir lock
  dir="$(dirname "$bin")"
  lock="$dir/.lock"
  command -v go >/dev/null 2>&1 && mkdir -p "$dir" || return 1
  if ! mkdir "$lock" 2>/dev/null; then
    if [ -n "$(find "$lock" -maxdepth 0 -mmin +10 2>/dev/null)" ]; then
      rm -rf "$lock"
      mkdir "$lock" 2>/dev/null || return 0
    else
      return 0 # another call is building
    fi
  fi
  (
    trap 'rm -rf "$lock"' EXIT
    build_now "$bin" "$stamp"
    [ $? -eq 3 ] && printf '%s\n' "$stamp" >"$dir/failed"
  ) </dev/null >/dev/null 2>&1 &
  return 0
}

# Print the path of a gitsize binary built from $ROOT. Each checkout gets its
# own cache entry, rebuilt when a checksum of its source changes. Compiling
# never happens inside the hook call: a missing or outdated build is started
# in the background, and meanwhile an older build is used if there is one.
# Exit status: 0 with a path printed, 2 while the first build is running,
# 1 when no binary is available.
cached_build() {
  [ -n "$CACHE" ] && [ -f "$ROOT/go.mod" ] && [ -d "$ROOT/cmd/gitsize" ] || return 1

  local key dir bin stamp failed
  key="$(printf '%s' "$ROOT" | cksum | cut -d' ' -f1)"
  dir="$CACHE/bin/$key"
  bin="$dir/gitsize$EXE"
  stamp="$( (cd "$ROOT" && find go.mod cmd internal -type f \( -name '*.go' -o -name go.mod \) -exec cksum {} + 2>/dev/null) |
    LC_ALL=C sort | cksum | cut -d' ' -f1)"
  if [ -x "$bin" ] && [ "$(cat "$dir/stamp" 2>/dev/null)" = "$stamp" ]; then
    printf '%s\n' "$bin"
    return 0
  fi

  # A build of this exact source that failed recently is not retried yet.
  failed=""
  if [ "$(cat "$dir/failed" 2>/dev/null)" = "$stamp" ] && [ -z "$(find "$dir/failed" -mmin +10 2>/dev/null)" ]; then
    failed=1
  fi
  local started=""
  if [ -z "$failed" ] && start_build "$bin" "$stamp"; then
    started=1
  fi
  if [ -x "$bin" ]; then # an older build beats no guard at all
    printf '%s\n' "$bin"
    return 0
  fi
  [ -n "$started" ] && return 2
  return 1
}

is_abs_exe() {
  is_abs "$1" && [ -x "$1" ] && [ ! -d "$1" ]
}

GITSIZE=""
BUILDING=""
if [ -n "${GITSIZE_BIN:-}" ] && is_abs_exe "$GITSIZE_BIN"; then
  GITSIZE="$GITSIZE_BIN"
else
  GITSIZE="$(cached_build)"
  case $? in
    0) ;;
    2) GITSIZE="" BUILDING=1 ;;
    *) GITSIZE="" ;;
  esac
  if [ -z "$GITSIZE" ] && ! { GITSIZE="$(command -v gitsize 2>/dev/null)" && is_abs_exe "$GITSIZE"; }; then
    GITSIZE=""
  fi
fi

is_git_staging_command() {
  if ! printf '%s' "$PAYLOAD" | tr '\r\n\t' '   ' | grep -Eq '"tool_name"[[:space:]]*:[[:space:]]*"(Bash|PowerShell)"'; then
    return 1
  fi
  local flat cmd
  flat="$(printf '%s' "$PAYLOAD" | tr '\r\n\t' '   ')"
  cmd="$(printf '%s' "$flat" | sed -nE 's/.*"command"[[:space:]]*:[[:space:]]*"(([^"\\]|\\.)*)".*/\1/p' | sed 's/\\[ntr]/ /g')"
  if [ -z "$cmd" ]; then
    cmd="${flat#*\"command\"}"
  fi
  if printf '%s' "$cmd" | grep -Eqi '(^|[^[:alnum:]_.-])git([^[:alnum:]_-]|$)' &&
    printf '%s' "$cmd" | grep -Eq '(^|[^[:alnum:]_-])(add|stage|commit|update-index)([^[:alnum:]_-]|$)'; then
    return 0
  fi
  return 1
}

if [ -z "$GITSIZE" ]; then
  if [ -n "$BUILDING" ] && is_git_staging_command; then
    printf '%s\n' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"gitsize-guard is still building its checker (first run after install or update), so this git command was not size-checked. Retry it in a minute, or approve it if you are sure it adds no large files."}}'
  elif is_git_staging_command; then
    printf '%s\n' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"gitsize-guard is installed but inactive: no gitsize binary was found or could be built. Install Go 1.22+ so the plugin can build one, or set GITSIZE_BIN to an absolute path. This git command was not size-checked."}}'
  fi
  exit 0
fi

if OUT="$(printf '%s' "$PAYLOAD" | "$GITSIZE" hook 2>/dev/null)"; then
  if [ -n "$OUT" ]; then
    printf '%s\n' "$OUT"
  fi
  exit 0
fi

if is_git_staging_command; then
  printf '%s\n' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"gitsize-guard could not run: the gitsize binary crashed or produced no output. This git command was not size-checked."}}'
fi
exit 0
