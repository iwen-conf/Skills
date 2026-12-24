#!/usr/bin/env bash
set -euo pipefail

# Must run on bash 3.2: no associative arrays, mapfile, ${x,,} or ((x++)) under set -e, and arrays
# that may be empty are expanded as ${a[@]+"${a[@]}"} because of set -u.

export GIT_OPTIONAL_LOCKS=0 GIT_LITERAL_PATHSPECS=1 PYTHONDONTWRITEBYTECODE=1

PROG=gate.sh
SHOW_MAX=20
TOOL_LINES=10

usage() {
  cat <<'EOF'
usage: gate.sh start [--task <slug>] [--scope <file>] [--require-check <name>]... [--forbid-pattern <regex>]... [--delivery-ceiling <stage>] [--force]
       gate.sh red [--task <slug>] [--allow <path>]... -- <test command> [args...]
       gate.sh check [--task <slug>] [--max-files N] [--strict] [--scope <file>] [--frozen <glob>]... [--forbid-pattern <regex>]... [--delivery-ceiling <stage>] [--require-red] [--require-check <name>]... [--allow-delete <path>]...

start   Record HEAD, `git status` entries and content hashes of files that are already dirty
        or untracked into .arc/artifacts/<slug>/baseline.json. Refuses to overwrite an
        existing baseline unless --force is given.
red     Run a test command that must fail before the production code exists and record it in
        .arc/artifacts/<slug>/red/. Until a red run has failed on an assertion, any changed file
        that is neither a test nor a doc refuses the run, except paths named by --allow (a
        signature stub or test scaffolding; their added lines are recorded). A passing command, or
        one that runs no test, is refused. Output that looks like a build or import error is
        recorded as kind=build: add the minimal stub and run red again.
        Test entrypoints and working directories must be outside .arc/artifacts; that tree
        holds passive evidence, not owning tests. Inline commands and Go overlays cannot
        establish an owning test source. Log/report output paths may use the artifact tree.
check   Check the change set since the baseline: placeholders, suppressions, go-file-lines
        (<=1200 lines per authored .go file), go-comments (diff-added Go func/test comment headers),
        format, lint/typecheck (changed .sql files: sqlfluff under the project's config, squawk when
        .squawk.toml exists), affected tests, red records, scope. Prints one line per check and writes
        the full report to .arc/artifacts/<slug>/reports/gate-<timestamp>.txt.

--task <slug>    artifact slug (default: current branch name, else "default")
--max-files N    scope WARN threshold (default 20)
--strict         run the full test suite of every detected stack
--scope <file>   one glob per line, # comments allowed; * also matches /, a trailing /
                 or a bare directory matches everything below it; start freezes it,
                 check inherits it and an extra scope can only narrow it
--require-check <name> freeze a required check family (tests, format, lint, red-first, etc.)
                 at start; check can add requirements but cannot omit frozen ones
--allow-delete <path> check only: exact repo-relative file authorized for deletion;
                 write scope alone never authorizes removal
--frozen <glob>  check only: repeatable path/glob of Wave 0 frozen contracts that must not change
--forbid-pattern <regex> freeze a forbidden regex at start (or add on check); fails if matched in changed or in-scope files
--delivery-ceiling <stage> freeze max authorized delivery stage (edit_only|commit|push|pr_open|pr_merge|deploy)
--allow <path>   red only: non-test file that may change before the first red (repeatable)
--require-red    fail unless a red record failed on an assertion and every recorded red
                 command now passes; red records are re-run whenever they exist

Exit status: 0 no check failed, 1 a check failed or start refused, 2 usage or environment error.
The gate never stages, commits, stashes, formats or otherwise rewrites files.
EOF
}

die() {
  printf '%s: %s\n' "$PROG" "$*" >&2
  exit 2
}

SCRIPT_PATH="${BASH_SOURCE[0]}"
while [ -L "$SCRIPT_PATH" ]; do
  LINK_DIR="$(cd -- "$(dirname -- "$SCRIPT_PATH")" && pwd)"
  SCRIPT_PATH="$(readlink "$SCRIPT_PATH")"
  case "$SCRIPT_PATH" in
    /*) ;;
    *) SCRIPT_PATH="$LINK_DIR/$SCRIPT_PATH" ;;
  esac
done
SCRIPT_DIR="$(cd -- "$(dirname -- "$SCRIPT_PATH")" && pwd)"
GATE_HELPER="$SCRIPT_DIR/gate_helper.py"
[ -f "$GATE_HELPER" ] || die "missing helper script: $GATE_HELPER"

py() { python3 "$GATE_HELPER" "$@"; }

say() { printf '%s\n' "$*"; }
rec() { printf '%s\n' "$*" >>"$TMP/summary"; }
out() {
  say "$@"
  rec "$@"
}

emit() {
  local text="$1: $2"
  if [ $# -ge 3 ]; then text="$text($3)"; fi
  out "$text"
  case $2 in
    FAIL) FAIL_N=$((FAIL_N + 1)) ;;
    NOT_RUN) NOT_RUN_N=$((NOT_RUN_N + 1)) ;;
    WARN) WARN_N=$((WARN_N + 1)) ;;
  esac
}

list_capped() {
  local n=0 line
  while IFS= read -r line; do
    line=${line#./}
    n=$((n + 1))
    if [ $n -le $SHOW_MAX ]; then out "  $line"; else rec "  $line"; fi
  done <"$1"
  if [ $n -gt $SHOW_MAX ]; then say "  +$((n - SHOW_MAX)) more"; fi
}

rel() { printf '%s' "${1#"$ROOT"/}"; }

rel_dir() {
  case $1 in
    "$ROOT" | "$ROOT/.") printf . ;;
    *) rel "$1" ;;
  esac
}

short() {
  case $1 in
    '' | none) printf none ;;
    *) printf '%s' "${1:0:12}" ;;
  esac
}

sfx() {
  if [ "$1" = . ]; then SFX=; else SFX="@$1"; fi
}

current_head() { git rev-parse -q --verify 'HEAD^{commit}' 2>/dev/null || true; }

empty_tree() { git hash-object -t tree /dev/null; }

have() { command -v "$1" >/dev/null 2>&1; }

rust_compiles_here() { [ "$(uname -s)" != Darwin ] && have cargo; }

remote_rust_receipt_path() {
  if [ -n "${ARC_REMOTE_RUST_RECEIPT:-}" ] && [ -f "$ARC_REMOTE_RUST_RECEIPT" ]; then
    printf '%s\n' "$ARC_REMOTE_RUST_RECEIPT"
    return 0
  fi
  if [ -n "${ARTDIR:-}" ] && [ -f "$ARTDIR/remote-rust-receipt.json" ]; then
    printf '%s\n' "$ARTDIR/remote-rust-receipt.json"
    return 0
  fi
  return 1
}

emit_remote_rust_receipt() {
  local kind=$1 label=$2 missing=$3 receipt i
  receipt=$(remote_rust_receipt_path) || {
    emit "$label" NOT_RUN "$missing"
    return 0
  }
  : >"$TMP/rust-changed"
  i=0
  while [ $i -lt ${#G_FILES[@]} ]; do
    if [ "${G_ROOTS[$i]}" = "$r" ]; then
      printf '%s\0' "${G_FILES[$i]}" >>"$TMP/rust-changed"
    fi
    i=$((i + 1))
  done
  py remote-rust-receipt "$receipt" "$ROOT" "$r" "$kind" "$TMP/rust-changed" >"$TMP/rust-receipt.json"
  local verdict detail
  verdict=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("verdict",""))' "$TMP/rust-receipt.json")
  detail=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("detail",""))' "$TMP/rust-receipt.json")
  if [ "$verdict" = PASS ]; then
    emit "$label" PASS "$detail"
  else
    emit "$label" FAIL "${detail:-invalid remote rust receipt}"
  fi
}

jsdom_node_env_args() {
  JSDOM_ENV=()
  if [ -n "${NODE_OPTIONS:-}" ]; then
    return 0
  fi
  if [ ! -f "$ROOT/$r/package.json" ]; then
    return 0
  fi
  if [ "$(py package-has-jsdom "$ROOT/$r/package.json")" != 1 ]; then
    return 0
  fi
  if ! have node; then
    return 0
  fi
  if node --help 2>&1 | grep -F -- '--no-experimental-webstorage' >/dev/null; then
    JSDOM_ENV=(NODE_OPTIONS=--no-experimental-webstorage)
  fi
}

run_tool() {
  local dir=$1
  shift
  if (cd "$dir" && "$@") >"$TMP/out" 2>&1 </dev/null; then RC=0; else RC=$?; fi
  {
    printf '\n$ (cd %s &&' "$(rel_dir "$dir")"
    printf ' %q' "$@"
    printf ') -> exit %s\n' "$RC"
    cat "$TMP/out"
  } >>"$TMP/details"
}

show_output() {
  local n=0 line total
  total=$(grep -c '[^[:space:]]' "$TMP/out" || true)
  while [ $n -lt $TOOL_LINES ] && IFS= read -r line; do
    case $line in *[![:space:]]*) ;; *) continue ;; esac
    say "    $line"
    n=$((n + 1))
  done <"$TMP/out"
  if [ "$total" -gt $TOOL_LINES ]; then say "    (+$((total - TOOL_LINES)) more lines in the report)"; fi
}

tool_verdict() {
  if [ "$RC" -eq 0 ]; then
    case $1 in
      tests*)
        if [ "$(py zero-tests "$TMP/out")" = 1 ]; then
          emit "$1" NOT_RUN "zero tests executed"
          return 0
        fi
        ;;
    esac
    emit "$1" PASS
  elif [ "$RC" -eq 127 ]; then
    emit "$1" NOT_RUN "$2: command not found (exit 127)"
    show_output
  else
    emit "$1" FAIL "$2 exit $RC"
    show_output
  fi
}

is_kind() {
  case $1 in
    go) case $2 in *.go) return 0 ;; esac ;;
    gomod) case $2 in *.go | go.mod | */go.mod | go.sum | */go.sum) return 0 ;; esac ;;
    js) case $2 in *.js | *.jsx | *.mjs | *.cjs | *.ts | *.tsx | *.mts | *.cts | *.vue | *.svelte | *.astro) return 0 ;; esac ;;
    tsproj)
      case $2 in
        *.js | *.jsx | *.mjs | *.cjs | *.ts | *.tsx | *.mts | *.cts | *.vue | *.svelte | *.astro) return 0 ;;
        tsconfig*.json | */tsconfig*.json | package.json | */package.json) return 0 ;;
      esac
      ;;
    web)
      case $2 in
        *.js | *.jsx | *.mjs | *.cjs | *.ts | *.tsx | *.mts | *.cts | *.vue | *.svelte | *.astro) return 0 ;;
        *.css | *.scss | *.less | *.html) return 0 ;;
      esac
      ;;
    py) case $2 in *.py | *.pyi) return 0 ;; esac ;;
    rs) case $2 in *.rs) return 0 ;; esac ;;
    rsproj) case $2 in *.rs | Cargo.toml | */Cargo.toml | Cargo.lock | */Cargo.lock) return 0 ;; esac ;;
    dart | dartproj) case $2 in *.dart | pubspec.yaml | */pubspec.yaml) return 0 ;; esac ;;
  esac
  return 1
}

nearest_marker() {
  local p=$1 d m
  shift
  case $p in */*) d=${p%/*} ;; *) d=. ;; esac
  NEAREST=
  while :; do
    for m in "$@"; do
      if [ -e "$ROOT/$d/$m" ]; then
        NEAREST=$d
        return 0
      fi
    done
    if [ "$d" = . ]; then return 0; fi
    case $d in */*) d=${d%/*} ;; *) d=. ;; esac
  done
}

add_root() {
  local r
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    if [ "$r" = "$1" ]; then return 0; fi
  done
  U_ROOTS+=("$1")
}

group_by_marker() {
  local kind=$1 include_root=$2 fallback=$3 f m
  shift 3
  G_FILES=() G_ROOTS=() U_ROOTS=()
  if [ "$include_root" = 1 ]; then
    for m in "$@"; do
      if [ -e "$ROOT/$m" ]; then
        U_ROOTS=(.)
        break
      fi
    done
  fi
  for f in ${CHANGED[@]+"${CHANGED[@]}"}; do
    is_kind "$kind" "$f" || continue
    nearest_marker "$f" "$@"
    if [ -z "$NEAREST" ]; then NEAREST=$fallback; fi
    if [ -z "$NEAREST" ]; then continue; fi
    G_FILES+=("$f")
    G_ROOTS+=("$NEAREST")
    add_root "$NEAREST"
  done
}

files_for_root() {
  local i=0 relpath
  R_FILES=() R_EXIST=()
  while [ $i -lt ${#G_FILES[@]} ]; do
    if [ "${G_ROOTS[$i]}" = "$1" ]; then
      relpath=${G_FILES[$i]}
      if [ "$1" != . ]; then relpath=${relpath#"$1"/}; fi
      R_FILES+=("$relpath")
      if [ -f "$ROOT/${G_FILES[$i]}" ] && [ ! -L "$ROOT/${G_FILES[$i]}" ]; then R_EXIST+=("./$relpath"); fi
    fi
    i=$((i + 1))
  done
}

find_node_bin() {
  local d=$1
  NODE_BIN=
  while :; do
    if [ -f "$ROOT/$d/node_modules/.bin/$2" ] && [ -x "$ROOT/$d/node_modules/.bin/$2" ]; then
      NODE_BIN=$ROOT/$d/node_modules/.bin/$2
      return 0
    fi
    if [ "$d" = . ]; then return 1; fi
    case $d in */*) d=${d%/*} ;; *) d=. ;; esac
  done
}

find_py_tool() {
  TOOL=
  if [ -x "$ROOT/$2/.venv/bin/$1" ]; then
    TOOL=$ROOT/$2/.venv/bin/$1
  elif [ -x "$ROOT/.venv/bin/$1" ]; then
    TOOL=$ROOT/.venv/bin/$1
  else
    TOOL=$(command -v "$1" 2>/dev/null || true)
  fi
  [ -n "$TOOL" ]
}

find_pytest() {
  if [ -x "$ROOT/.venv/bin/python" ] && "$ROOT/.venv/bin/python" -c 'import pytest' >/dev/null 2>&1; then
    PYTEST=("$ROOT/.venv/bin/python" -m pytest)
    return 0
  fi
  if have pytest; then
    PYTEST=(pytest)
    return 0
  fi
  return 1
}

dir_has_go() {
  local x
  for x in "$1"/*.go; do
    if [ -f "$x" ]; then return 0; fi
  done
  return 1
}

add_pkg() {
  local p
  for p in ${PKGS[@]+"${PKGS[@]}"}; do
    if [ "$p" = "$1" ]; then return 0; fi
  done
  PKGS+=("$1")
}

go_packages() {
  local f d
  PKGS=()
  for f in ${R_FILES[@]+"${R_FILES[@]}"}; do
    case $f in
      go.mod | go.sum)
        PKGS=(./...)
        return 0
        ;;
    esac
    case /$f in */testdata/* | */vendor/* | */_* | */.*) continue ;; esac
    case $f in */*) d=./${f%/*} ;; *) d=. ;; esac
    if dir_has_go "$ROOT/$1/$d"; then add_pkg "$d"; fi
  done
}

check_hits() {
  local n
  n=$(wc -l <"$2" | tr -d ' ')
  if [ "$n" -eq 0 ]; then
    emit "$1" PASS
    return 0
  fi
  if [ "$n" -eq 1 ]; then emit "$1" FAIL "1 hit"; else emit "$1" FAIL "$n hits"; fi
  list_capped "$2"
}

check_format() {
  local any=0 r n f
  group_by_marker go 0 .
  files_for_root .
  GO_FILES=()
  for f in ${R_EXIST[@]+"${R_EXIST[@]}"}; do
    case $f in */testdata/* | ./vendor/* | */vendor/*) continue ;; esac
    GO_FILES+=("$f")
  done
  if [ ${#GO_FILES[@]} -gt 0 ]; then
    any=1
    if ! have gofmt; then
      emit "format(go)" NOT_RUN "gofmt not installed"
    else
      run_tool "$ROOT" gofmt -l "${GO_FILES[@]}"
      if [ "$RC" -ne 0 ]; then
        tool_verdict "format(go)" gofmt
      elif [ -s "$TMP/out" ]; then
        n=$(wc -l <"$TMP/out" | tr -d ' ')
        emit "format(go)" FAIL "$n file(s) not gofmt-formatted"
        list_capped "$TMP/out"
      else
        emit "format(go)" PASS
      fi
    fi
  fi

  group_by_marker web 0 . package.json
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    files_for_root "$r"
    [ ${#R_EXIST[@]} -gt 0 ] || continue
    any=1
    sfx "$r"
    if find_node_bin "$r" vp; then
      run_tool "$ROOT/$r" "$NODE_BIN" fmt --check "${R_EXIST[@]}"
      tool_verdict "format(web$SFX)" "vp fmt"
    elif find_node_bin "$r" prettier; then
      run_tool "$ROOT/$r" "$NODE_BIN" --check "${R_EXIST[@]}"
      tool_verdict "format(web$SFX)" prettier
    else
      emit "format(web$SFX)" NOT_RUN "no local Vite+ or prettier"
    fi
  done

  group_by_marker py 0 .
  files_for_root .
  if [ ${#R_EXIST[@]} -gt 0 ]; then
    any=1
    if find_py_tool ruff .; then
      run_tool "$ROOT" "$TOOL" format --check --no-cache "${R_EXIST[@]}"
      tool_verdict "format(python)" "ruff format"
    else
      emit "format(python)" NOT_RUN "ruff not installed"
    fi
  fi

  group_by_marker rs 0 "" Cargo.toml
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    files_for_root "$r"
    [ ${#R_EXIST[@]} -gt 0 ] || continue
    any=1
    sfx "$r"
    if ! have cargo; then
      emit "format(rust$SFX)" NOT_RUN "cargo not installed"
    elif ! cargo fmt --version >/dev/null 2>&1; then
      emit "format(rust$SFX)" NOT_RUN "rustfmt not installed"
    else
      run_tool "$ROOT/$r" cargo fmt --check
      tool_verdict "format(rust$SFX)" "cargo fmt"
    fi
  done

  if [ $any -eq 0 ]; then emit format NOT_RUN "no changed files with a known formatter"; fi
}

pick_typechecker() {
  local prefer=mypy
  if [ -f "$ROOT/$1/pyrightconfig.json" ] || grep -q '^\[tool\.pyright\]' "$ROOT/$1/pyproject.toml" 2>/dev/null; then
    prefer=pyright
  fi
  for TOOL_NAME in "$prefer" mypy pyright; do
    if find_py_tool "$TOOL_NAME" "$1"; then return 0; fi
  done
  return 1
}

sqlfluff_configured() {
  local f d
  if grep -qs '^\[tool\.sqlfluff' "$ROOT/pyproject.toml" || grep -qs '^\[sqlfluff' "$ROOT/setup.cfg" "$ROOT/tox.ini"; then
    return 0
  fi
  for f in "${SQL_FILES[@]}"; do
    d=$f
    while :; do
      case $d in */*) d=${d%/*} ;; *) d=. ;; esac
      if [ -f "$ROOT/$d/.sqlfluff" ]; then return 0; fi
      if [ "$d" = . ]; then break; fi
    done
  done
  return 1
}

check_sql() {
  local f
  SQL_FILES=()
  for f in ${CHANGED[@]+"${CHANGED[@]}"}; do
    case $f in *.sql) if [ -f "$ROOT/$f" ]; then SQL_FILES+=("./$f"); fi ;; esac
  done
  [ ${#SQL_FILES[@]} -gt 0 ] || return 1
  # The dialect is a project decision: lint only under the project's sqlfluff config.
  if ! sqlfluff_configured; then
    emit "lint(sql)" NOT_RUN "no sqlfluff config naming the dialect"
  elif ! find_py_tool sqlfluff .; then
    emit "lint(sql)" NOT_RUN "sqlfluff not installed"
  else
    run_tool "$ROOT" "$TOOL" lint "${SQL_FILES[@]}"
    tool_verdict "lint(sql)" "sqlfluff lint"
  fi
  if [ -f "$ROOT/.squawk.toml" ]; then
    if find_py_tool squawk .; then
      run_tool "$ROOT" "$TOOL" "${SQL_FILES[@]}"
      tool_verdict "lint(sql-migration)" squawk
    else
      emit "lint(sql-migration)" NOT_RUN "squawk not installed"
    fi
  fi
  return 0
}

check_lint() {
  local any=0 r
  group_by_marker gomod 1 "" go.mod
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    go_packages "$r"
    if [ ${#PKGS[@]} -eq 0 ]; then
      emit "lint(go$SFX)" NOT_RUN "no changed Go packages"
    elif ! have go; then
      emit "lint(go$SFX)" NOT_RUN "go not installed"
    else
      run_tool "$ROOT/$r" go vet "${PKGS[@]}"
      tool_verdict "lint(go$SFX)" "go vet"
    fi
  done

  group_by_marker tsproj 1 "" tsconfig.json
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    if [ ${#R_FILES[@]} -eq 0 ]; then
      emit "lint(ts$SFX)" NOT_RUN "no changed TS/JS files"
    elif find_node_bin "$r" vp; then
      run_tool "$ROOT/$r" "$NODE_BIN" check
      tool_verdict "lint(ts$SFX)" "vp check"
    elif find_node_bin "$r" tsc; then
      run_tool "$ROOT/$r" "$NODE_BIN" --noEmit
      tool_verdict "lint(ts$SFX)" tsc
    else
      emit "lint(ts$SFX)" NOT_RUN "no local Vite+ or typescript"
    fi
  done

  group_by_marker py 1 "" pyproject.toml setup.cfg
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    if [ ${#R_EXIST[@]} -eq 0 ]; then
      emit "lint(python$SFX)" NOT_RUN "no changed Python files"
    elif ! pick_typechecker "$r"; then
      emit "lint(python$SFX)" NOT_RUN "mypy/pyright not installed"
    elif [ "$TOOL_NAME" = mypy ]; then
      run_tool "$ROOT/$r" "$TOOL" --cache-dir=/dev/null "${R_EXIST[@]}"
      tool_verdict "lint(python$SFX)" mypy
    else
      run_tool "$ROOT/$r" "$TOOL" "${R_EXIST[@]}"
      tool_verdict "lint(python$SFX)" pyright
    fi
  done

  group_by_marker rsproj 1 "" Cargo.toml
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    if [ ${#R_FILES[@]} -eq 0 ]; then
      emit "lint(rust$SFX)" NOT_RUN "no changed Rust files"
    elif ! rust_compiles_here; then
      emit_remote_rust_receipt lint "lint(rust$SFX)" "no Rust compilation on macOS; run cargo clippy on the remote build host and cite it"
    elif ! have cargo; then
      emit "lint(rust$SFX)" NOT_RUN "cargo not installed"
    elif ! cargo clippy --version >/dev/null 2>&1; then
      emit "lint(rust$SFX)" NOT_RUN "clippy not installed"
    else
      run_tool "$ROOT/$r" cargo clippy --quiet -- -D warnings
      tool_verdict "lint(rust$SFX)" "cargo clippy"
    fi
  done

  if check_sql; then any=1; fi

  if [ $any -eq 0 ]; then emit lint NOT_RUN "no supported stack detected"; fi
}

js_verdict() {
  if { [ "$RC" -eq 0 ] && grep -Eq 'No test files found|No tests found' "$TMP/out"; } || [ "$(py zero-tests "$TMP/out")" = 1 ]; then
    emit "tests(js$SFX)" NOT_RUN "no related tests found"
  else
    tool_verdict "tests(js$SFX)" "$1"
  fi
}

check_tests() {
  local any=0 unhandled=0 r m f
  for f in ${CHANGED[@]+"${CHANGED[@]}"}; do
    case $f in *.kt | *.kts | *.java | *.swift | *.ets | *.c | *.cc | *.cpp | *.h | *.rb | *.cs) unhandled=1 ;; esac
  done
  group_by_marker gomod 1 "" go.mod
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    if [ "$STRICT" -eq 1 ]; then PKGS=(./...); else go_packages "$r"; fi
    if [ ${#PKGS[@]} -eq 0 ]; then
      emit "tests(go$SFX)" NOT_RUN "no changed Go packages"
    elif ! have go; then
      emit "tests(go$SFX)" NOT_RUN "go not installed"
    else
      run_tool "$ROOT/$r" go test "${PKGS[@]}"
      if [ "$RC" -eq 0 ] && ! grep -q '^ok' "$TMP/out"; then
        emit "tests(go$SFX)" NOT_RUN "no Go test files in affected packages"
      else
        tool_verdict "tests(go$SFX)" "go test"
      fi
    fi
  done

  group_by_marker js 1 "" package.json
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    m=$(py js-bun-test "$ROOT/$r/package.json")
    if [ "$STRICT" -ne 1 ] && [ ${#R_EXIST[@]} -eq 0 ]; then
      emit "tests(js$SFX)" NOT_RUN "no changed JS/TS files"
    elif [ "$m" = 1 ]; then
      if have bun; then
        run_tool "$ROOT/$r" env CI=true bun run test
        js_verdict "bun run test"
      else
        emit "tests(js$SFX)" NOT_RUN "bun not installed for declared package test script"
      fi
    elif find_node_bin "$r" vp; then
      jsdom_node_env_args
      if [ "$STRICT" -eq 1 ]; then
        run_tool "$ROOT/$r" env ${JSDOM_ENV[@]+"${JSDOM_ENV[@]}"} CI=true "$NODE_BIN" test run
      else
        run_tool "$ROOT/$r" env ${JSDOM_ENV[@]+"${JSDOM_ENV[@]}"} CI=true "$NODE_BIN" test related --run --passWithNoTests "${R_EXIST[@]}"
      fi
      js_verdict "vp test"
    elif find_node_bin "$r" vitest; then
      jsdom_node_env_args
      if [ "$STRICT" -eq 1 ]; then
        run_tool "$ROOT/$r" env ${JSDOM_ENV[@]+"${JSDOM_ENV[@]}"} CI=true "$NODE_BIN" run
      else
        run_tool "$ROOT/$r" env ${JSDOM_ENV[@]+"${JSDOM_ENV[@]}"} CI=true "$NODE_BIN" related --run --passWithNoTests "${R_EXIST[@]}"
      fi
      js_verdict vitest
    elif find_node_bin "$r" jest; then
      if [ "$STRICT" -eq 1 ]; then
        run_tool "$ROOT/$r" env CI=true "$NODE_BIN" --ci
      else
        run_tool "$ROOT/$r" env CI=true "$NODE_BIN" --ci --passWithNoTests --findRelatedTests "${R_EXIST[@]}"
      fi
      js_verdict jest
    elif [ "$STRICT" -eq 1 ] && grep -q '"test"[[:space:]]*:' "$ROOT/$r/package.json"; then
      jsdom_node_env_args
      if [ ${#JSDOM_ENV[@]} -eq 0 ] && [ -z "${NODE_OPTIONS:-}" ] && [ -f "$ROOT/$r/frontend/package.json" ] && [ "$(py package-has-jsdom "$ROOT/$r/frontend/package.json")" = 1 ] && have node && node --help 2>&1 | grep -F -- '--no-experimental-webstorage' >/dev/null; then
        JSDOM_ENV=(NODE_OPTIONS=--no-experimental-webstorage)
      fi
      if have vp; then
        run_tool "$ROOT/$r" env ${JSDOM_ENV[@]+"${JSDOM_ENV[@]}"} CI=true vp run test
        tool_verdict "tests(js$SFX)" "vp run test"
      elif have bun; then
        run_tool "$ROOT/$r" env ${JSDOM_ENV[@]+"${JSDOM_ENV[@]}"} CI=true bun run test
        tool_verdict "tests(js$SFX)" "bun run test"
      elif have npm; then
        run_tool "$ROOT/$r" env ${JSDOM_ENV[@]+"${JSDOM_ENV[@]}"} CI=true npm test
        tool_verdict "tests(js$SFX)" "npm test"
      else
        emit "tests(js$SFX)" NOT_RUN "vp/bun/npm not installed for package test script"
      fi
    else
      emit "tests(js$SFX)" NOT_RUN "no local Vite+, vitest or jest"
    fi
  done

  group_by_marker py 0 .
  m=${#U_ROOTS[@]}
  for f in pyproject.toml setup.cfg setup.py pytest.ini tox.ini; do
    if [ -e "$ROOT/$f" ]; then m=$((m + 1)); fi
  done
  if [ "$m" -gt 0 ]; then
    any=1
    TARGETS=()
    if [ "$STRICT" -ne 1 ] && [ ${#U_ROOTS[@]} -gt 0 ]; then
      py pytests "$ROOT" "$TMP/changed" "$TMP/pytests"
      while IFS= read -r -d '' f; do TARGETS+=("./$f"); done <"$TMP/pytests"
    fi
    if [ "$STRICT" -ne 1 ] && [ ${#U_ROOTS[@]} -eq 0 ]; then
      emit "tests(python)" NOT_RUN "no changed Python files"
    elif [ "$STRICT" -ne 1 ] && [ ${#TARGETS[@]} -eq 0 ]; then
      emit "tests(python)" NOT_RUN "no tests found for changed Python files"
    elif ! find_pytest; then
      emit "tests(python)" NOT_RUN "pytest not installed"
    else
      run_tool "$ROOT" env PYTHONDONTWRITEBYTECODE=1 "${PYTEST[@]}" -q -p no:cacheprovider ${TARGETS[@]+"${TARGETS[@]}"}
      if [ "$RC" -eq 5 ]; then
        emit "tests(python)" NOT_RUN "no tests collected"
      else
        tool_verdict "tests(python)" pytest
      fi
    fi
  fi

  group_by_marker rsproj 1 "" Cargo.toml
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    if [ "$STRICT" -ne 1 ] && [ ${#R_FILES[@]} -eq 0 ]; then
      emit "tests(rust$SFX)" NOT_RUN "no changed Rust files"
    elif ! rust_compiles_here; then
      emit_remote_rust_receipt tests "tests(rust$SFX)" "no Rust compilation on macOS; run cargo test on the remote build host and cite it"
    elif ! have cargo; then
      emit "tests(rust$SFX)" NOT_RUN "cargo not installed"
    else
      run_tool "$ROOT/$r" cargo test --quiet
      tool_verdict "tests(rust$SFX)" "cargo test"
    fi
  done

  group_by_marker dartproj 1 "" pubspec.yaml
  for r in ${U_ROOTS[@]+"${U_ROOTS[@]}"}; do
    any=1
    sfx "$r"
    files_for_root "$r"
    TARGETS=()
    if [ "$STRICT" -eq 1 ]; then
      TARGETS=(test)
    else
      for f in ${R_EXIST[@]+"${R_EXIST[@]}"}; do
        case $f in *_test.dart) TARGETS+=("$f") ;; esac
      done
    fi
    if [ "$STRICT" -ne 1 ] && [ ${#R_EXIST[@]} -eq 0 ]; then
      emit "tests(dart$SFX)" NOT_RUN "no changed Dart files"
    elif [ "$STRICT" -ne 1 ] && [ ${#TARGETS[@]} -eq 0 ]; then
      emit "tests(dart$SFX)" NOT_RUN "no Dart test files in changeset"
    elif have flutter; then
      run_tool "$ROOT/$r" flutter test --no-pub "${TARGETS[@]}"
      tool_verdict "tests(dart$SFX)" "flutter test"
    elif have dart; then
      run_tool "$ROOT/$r" dart test "${TARGETS[@]}"
      tool_verdict "tests(dart$SFX)" "dart test"
    elif have mise; then
      run_tool "$ROOT/$r" mise exec -- flutter test --no-pub "${TARGETS[@]}"
      tool_verdict "tests(dart$SFX)" "mise exec -- flutter test"
    else
      emit "tests(dart$SFX)" NOT_RUN "flutter/dart not installed"
    fi
  done

  if [ $any -eq 1 ] && [ $unhandled -eq 0 ]; then return 0; fi
  if [ -f "$ROOT/Makefile" ] && grep -q '^test:' "$ROOT/Makefile"; then
    if [ "$STRICT" -ne 1 ]; then
      emit "tests(make)" NOT_RUN "make test is a full suite; run with --strict"
    elif ! have make; then
      emit "tests(make)" NOT_RUN "make not installed"
    else
      run_tool "$ROOT" make test
      tool_verdict "tests(make)" "make test"
    fi
  elif [ "$unhandled" -eq 1 ]; then
    emit 'tests(native)' NOT_RUN "changed native source has no integrated test runner; obtain its owning runtime checks"
  else
    emit tests NOT_RUN "no test runner detected"
  fi
}

check_red() {
  local info total asserted ncmd i=1 cwd arg failed=0
  info=$(py redplan "$ARTDIR" "$ROOT" "$TMP")
  read -r total asserted ncmd <<<"$info"
  if [ -s "$TMP/redblocked" ]; then
    emit red-first FAIL "artifact or unverified test inputs/evidence"
    list_capped "$TMP/redblocked"
    return 0
  fi
  if [ "$total" -eq 0 ]; then
    if [ "$REQUIRE_RED" -eq 1 ]; then
      emit red-first FAIL "no red record: run gate.sh red -- <test command> before the first production edit"
    fi
    return 0
  fi
  if [ "$asserted" -eq 0 ]; then
    emit red-first FAIL "no red run failed on an assertion (build or import errors only)"
  else
    while [ $i -le "$ncmd" ]; do
      RED_ARGV=()
      while IFS= read -r -d '' arg; do RED_ARGV+=("$arg"); done <"$TMP/redargv.$i"
      cwd=$(cat "$TMP/redcwd.$i")
      run_tool "$ROOT/$cwd" "${RED_ARGV[@]}"
      if [ "$RC" -ne 0 ] || [ "$(py replay-kind "$TMP/out")" = none ]; then
        failed=$((failed + 1))
        cp "$TMP/out" "$TMP/redfail"
      fi
      i=$((i + 1))
    done
    if [ $failed -gt 0 ]; then
      emit red-first FAIL "$failed of $ncmd red command(s) still fail"
      cp "$TMP/redfail" "$TMP/out"
      show_output
    else
      emit red-first PASS
    fi
  fi
  if [ -s "$TMP/redwarn" ]; then
    emit red-hygiene WARN "$(grep -c . "$TMP/redwarn") item(s)"
    list_capped "$TMP/redwarn"
  fi
}

load_scope() {
  local line
  SCOPE_GLOBS=()
  while IFS= read -r line || [ -n "$line" ]; do
    line=${line%$'\r'}
    case $line in *' #'*) line=${line%%' #'*} ;; esac
    line=${line#"${line%%[![:space:]]*}"}
    line=${line%"${line##*[![:space:]]}"}
    case $line in '' | '#'*) continue ;; esac
    SCOPE_GLOBS+=("${line#./}")
  done <"$SCOPE_FILE"
}

matches_glob() {
  local p=$1 g=${2#./} g_root
  case $g in */) g=$g* ;; esac
  # Globs must stay unquoted so they match as patterns.
  # shellcheck disable=SC2254
  case $p in $g | $g/*) return 0 ;; esac
  case $g in
    \*\*/?*)
      g_root=${g#\*\*/}
      # shellcheck disable=SC2254
      case $p in $g_root) return 0 ;; esac
      ;;
  esac
  return 1
}

in_scope() {
  local g matched=0
  if [ ${#BASE_SCOPE_GLOBS[@]} -gt 0 ]; then
    for g in ${BASE_SCOPE_GLOBS[@]+"${BASE_SCOPE_GLOBS[@]}"}; do
      if matches_glob "$1" "$g"; then matched=1; break; fi
    done
    [ "$matched" -eq 1 ] || return 1
  fi
  if [ ${#SCOPE_GLOBS[@]} -gt 0 ]; then
    for g in ${SCOPE_GLOBS[@]+"${SCOPE_GLOBS[@]}"}; do
      if matches_glob "$1" "$g"; then return 0; fi
    done
    return 1
  fi
  [ ${#BASE_SCOPE_GLOBS[@]} -gt 0 ]
}

check_frozen() {
  local f g joined= i=0
  [ ${#FROZEN[@]} -gt 0 ] || return 0
  FROZEN_HITS=()
  for f in ${CHANGED[@]+"${CHANGED[@]}"}; do
    for g in "${FROZEN[@]}"; do
      if matches_glob "$f" "$g"; then
        FROZEN_HITS+=("$f")
        break
      fi
    done
  done
  if [ ${#FROZEN_HITS[@]} -gt 0 ]; then
    for f in "${FROZEN_HITS[@]}"; do
      i=$((i + 1))
      if [ $i -gt $SHOW_MAX ]; then
        joined="$joined, +$((${#FROZEN_HITS[@]} - SHOW_MAX)) more"
        break
      fi
      if [ -z "$joined" ]; then joined=$f; else joined="$joined, $f"; fi
    done
    emit frozen FAIL "touched frozen contract: $joined"
    if [ ${#FROZEN_HITS[@]} -gt $SHOW_MAX ]; then
      for f in "${FROZEN_HITS[@]}"; do rec "  $f"; done
    fi
  else
    emit frozen PASS
  fi
}

check_scope() {
  local n=${#CHANGED[@]} f joined= i=0
  if [ -n "$SCOPE_FILE" ]; then load_scope; fi
  if [ "$n" -gt 0 ] && [ ${#SCOPE_GLOBS[@]} -eq 0 ] && [ ${#BASE_SCOPE_GLOBS[@]} -eq 0 ]; then
    emit scope FAIL "no declared scope; freeze --scope at start"
    return 0
  fi
  if [ ${#SCOPE_GLOBS[@]} -gt 0 ] || [ ${#BASE_SCOPE_GLOBS[@]} -gt 0 ]; then
    OUTSIDE=()
    for f in ${CHANGED[@]+"${CHANGED[@]}"}; do
      if ! in_scope "$f"; then OUTSIDE+=("$f"); fi
    done
    if [ ${#OUTSIDE[@]} -gt 0 ]; then
      for f in "${OUTSIDE[@]}"; do
        i=$((i + 1))
        if [ $i -gt $SHOW_MAX ]; then
          joined="$joined, +$((${#OUTSIDE[@]} - SHOW_MAX)) more"
          break
        fi
        if [ -z "$joined" ]; then joined=$f; else joined="$joined, $f"; fi
      done
      emit scope FAIL "outside scope: $joined"
      if [ ${#OUTSIDE[@]} -gt $SHOW_MAX ]; then
        for f in "${OUTSIDE[@]}"; do rec "  $f"; done
      fi
      return 0
    fi
  fi
  if [ "$n" -gt "$MAX_FILES" ]; then
    emit scope WARN "$n files > $MAX_FILES"
    printf '%s\n' "${CHANGED[@]}" >"$TMP/list"
    list_capped "$TMP/list"
  else
    emit scope PASS
  fi
}

check_deletions() {
  local f allowed p
  DELETED_OUTSIDE=()
  while IFS= read -r -d '' f; do
    allowed=0
    for p in ${ALLOW_DELETE[@]+"${ALLOW_DELETE[@]}"}; do
      if [ "$f" = "$p" ]; then allowed=1; break; fi
    done
    if [ "$allowed" -eq 0 ]; then DELETED_OUTSIDE+=("$f"); fi
  done <"$TMP/deleted"
  if [ ${#DELETED_OUTSIDE[@]} -gt 0 ]; then
    emit deletions FAIL "deleted files lack exact --allow-delete authorization"
    printf '%s\n' "${DELETED_OUTSIDE[@]}" >"$TMP/list"
    list_capped "$TMP/list"
  else
    emit deletions PASS
  fi
}

check_forbid_patterns() {
  [ ${#FORBID_PATTERNS[@]} -gt 0 ] || return 0
  : >"$TMP/effective-scope"
  if [ ${#SCOPE_GLOBS[@]} -gt 0 ]; then
    printf '%s\0' "${SCOPE_GLOBS[@]}" >"$TMP/effective-scope"
  elif [ ${#BASE_SCOPE_GLOBS[@]} -gt 0 ]; then
    printf '%s\0' "${BASE_SCOPE_GLOBS[@]}" >"$TMP/effective-scope"
  fi
  printf '%s\0' "${FORBID_PATTERNS[@]}" >"$TMP/forbid-patterns"
  py forbid-patterns "$ROOT" "$TMP/changed" "$TMP/effective-scope" "$TMP/forbid-patterns" >"$TMP/forbid-hits"
  if [ -s "$TMP/forbid-hits" ]; then
    emit forbid-patterns FAIL "matched forbidden pattern(s)"
    list_capped "$TMP/forbid-hits"
  else
    emit forbid-patterns PASS
  fi
}

check_worktrees() {
  local eff_ceiling git_dir git_common is_linked=0 req_wt=0 r
  eff_ceiling=${DELIVERY_CEILING:-${FROZEN_DELIVERY_CEILING:-}}
  git_dir=$(git rev-parse --path-format=absolute --git-dir 2>/dev/null || git rev-parse --git-dir 2>/dev/null || true)
  git_common=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null || git rev-parse --git-common-dir 2>/dev/null || true)
  if [ -n "$git_dir" ] && [ -n "$git_common" ] && [ "$git_dir" != "$git_common" ]; then
    is_linked=1
  fi
  for r in ${REQUIRED_CHECKS[@]+"${REQUIRED_CHECKS[@]}"}; do
    if [ "$r" = worktrees ]; then req_wt=1; break; fi
  done
  if [ "$is_linked" -eq 1 ]; then
    case $eff_ceiling in
      commit | push | pr_open | pr_merge | deploy)
        emit worktrees FAIL "delivery stage '$eff_ceiling' cannot run inside a linked child worktree; merge and land into target branch first"
        ;;
      *)
        emit worktrees PASS
        ;;
    esac
    return 0
  fi
  py worktree-residue "$ROOT" "$TMP/worktree-residue"
  if [ -s "$TMP/worktree-residue" ]; then
    case $eff_ceiling in
      commit | push | pr_open | pr_merge | deploy)
        emit worktrees FAIL "unmerged or lingering worktrees/branches must be merged and removed before '$eff_ceiling'"
        list_capped "$TMP/worktree-residue"
        ;;
      *)
        if [ "$req_wt" -eq 1 ]; then
          emit worktrees FAIL "unmerged or lingering worktrees/branches"
          list_capped "$TMP/worktree-residue"
        else
          emit worktrees WARN "active worktrees/branches not yet merged and cleaned"
          list_capped "$TMP/worktree-residue"
        fi
        ;;
    esac
  else
    emit worktrees PASS
  fi
}

check_requirements() {
  printf '%s\0' ${REQUIRED_CHECKS[@]+"${REQUIRED_CHECKS[@]}"} >"$TMP/required"
  if [ ${#REQUIRED_CHECKS[@]} -eq 0 ]; then : >"$TMP/required"; fi
  py required-checks "$TMP/changed" "$TMP/summary" "$TMP/required" >"$TMP/required-failures"
  if [ -s "$TMP/required-failures" ]; then
    emit required-checks FAIL "declared required checks did not pass"
    list_capped "$TMP/required-failures"
  else
    emit required-checks PASS
  fi
}

write_report() {
  local dir=$ARTDIR/reports stamp i=1 f frozen_spec=none
  if [ ${#FROZEN[@]} -gt 0 ]; then
    frozen_spec=
    for f in "${FROZEN[@]}"; do
      if [ -z "$frozen_spec" ]; then frozen_spec=$f; else frozen_spec="$frozen_spec,$f"; fi
    done
  fi
  mkdir -p "$dir"
  stamp=$(date -u +%Y%m%dT%H%M%SZ)
  REPORT=$dir/gate-$stamp.txt
  while [ -e "$REPORT" ]; do
    i=$((i + 1))
    REPORT=$dir/gate-$stamp-$i.txt
  done
  {
    printf '# arc gate report %s\n' "$stamp"
    printf '# options: max-files=%s strict=%s scope=%s frozen=%s require-red=%s\n' "$MAX_FILES" "$STRICT" "${SCOPE_FILE:-none}" "$frozen_spec" "$REQUIRE_RED"
    cat "$TMP/summary"
    printf '# summary: %s FAIL, %s NOT_RUN, %s WARN\n' "$FAIL_N" "$NOT_RUN_N" "$WARN_N"
    printf '\n## changed files (%s)\n' "${#CHANGED[@]}"
    for f in ${CHANGED[@]+"${CHANGED[@]}"}; do printf '%s\n' "$f"; done
    printf '\n## tool output\n'
    cat "$TMP/details"
  } >"$REPORT"
}

resolve_slug() {
  local raw=$TASK
  if [ -z "$raw" ]; then raw=$(git symbolic-ref --short -q HEAD 2>/dev/null || true); fi
  SLUG=$(printf '%s' "$raw" | LC_ALL=C tr -c 'A-Za-z0-9._-' '-')
  SLUG=${SLUG#"${SLUG%%[!.-]*}"}
  if [ -z "$SLUG" ]; then SLUG=default; fi
}

cmd_start() {
  local head branch count
  if [ -e "$BASELINE" ] && [ "$FORCE" -ne 1 ]; then
    printf '%s: baseline already exists: %s (use --force to overwrite)\n' "$PROG" "$(rel "$BASELINE")" >&2
    exit 1
  fi
  head=$(current_head)
  if [ -z "$head" ]; then head=none; fi
  branch=$(git symbolic-ref --short -q HEAD 2>/dev/null || true)
  mkdir -p "$ARTDIR"
  SCOPE_GLOBS=()
  if [ -n "$SCOPE_FILE" ]; then
    load_scope
    [ ${#SCOPE_GLOBS[@]} -gt 0 ] || die "scope file is empty"
  fi
  : >"$TMP/start-scope"
  : >"$TMP/start-required"
  : >"$TMP/start-forbid"
  if [ ${#SCOPE_GLOBS[@]} -gt 0 ]; then printf '%s\0' "${SCOPE_GLOBS[@]}" >"$TMP/start-scope"; fi
  if [ ${#REQUIRED_CHECKS[@]} -gt 0 ]; then printf '%s\0' "${REQUIRED_CHECKS[@]}" >"$TMP/start-required"; fi
  if [ ${#FORBID_PATTERNS[@]} -gt 0 ]; then
    printf '%s\0' "${FORBID_PATTERNS[@]}" >"$TMP/start-forbid"
    py validate-patterns "$TMP/start-forbid"
  fi
  count=$(py snapshot "$ROOT" "$ARTDIR" "$head" "$branch" "$SLUG" "$BASELINE" "$TMP/start-scope" "$TMP/start-required" "$TMP/start-forbid" "$DELIVERY_CEILING")
  say "baseline: recorded $(rel "$BASELINE") (head $(short "$head"), $count pre-existing dirty or untracked file(s))"
}

cmd_red() {
  local bl_head base f result kind record
  if [ ! -f "$BASELINE" ]; then
    printf '%s: no baseline for task %s; run gate.sh start first\n' "$PROG" "$SLUG" >&2
    exit 1
  fi
  bl_head=$(py head "$BASELINE")
  if [ "$bl_head" = none ]; then
    base=$(empty_tree)
  elif git cat-file -e "$bl_head^{commit}" 2>/dev/null; then
    base=$bl_head
  else
    die "baseline head $(short "$bl_head") not found; rerun gate.sh start --force"
  fi
  : >"$TMP/allow"
  for f in ${ALLOW[@]+"${ALLOW[@]}"}; do
    case $f in /*) ;; *) f=$ORIG_PWD/$f ;; esac
    printf '%s\0' "$f" >>"$TMP/allow"
  done
  : >"$TMP/summary"
  : >"$TMP/argv"
  for f in "${RED_CMD[@]}"; do printf '%s\0' "$f" >>"$TMP/argv"; done
  py redprep "$ROOT" "$base" "$BASELINE" "$ARTDIR" "$TMP/allow" "$TMP/redstate" "$(rel_dir "$ORIG_PWD")" "$TMP/argv"
  if [ -s "$TMP/redstate.inputs" ]; then
    say "red: refused: artifact or unverified test inputs; keep owning tests outside .arc/artifacts:"
    list_capped "$TMP/redstate.inputs"
    exit 1
  fi
  if [ -s "$TMP/redstate.blocked" ]; then
    say "red: refused: production files changed before the first failing test:"
    tr '\0' '\n' <"$TMP/redstate.blocked" >"$TMP/list"
    list_capped "$TMP/list"
    say "  discard your own pre-red edits, or name a signature stub or test scaffolding file with --allow"
    exit 1
  fi
  if (cd "$ORIG_PWD" && "${RED_CMD[@]}") >"$TMP/out" 2>&1 </dev/null; then RC=0; else RC=$?; fi
  case $RC in
    0)
      say "red: refused: the command passed before the implementation, so it does not test the missing behavior"
      show_output
      exit 1
      ;;
    126 | 127)
      say "red: harness error: the command could not run (exit $RC)"
      show_output
      exit 2
      ;;
  esac
  cp "$TMP/out" "$TMP/redlog"
  result=$(py redrecord "$ARTDIR" "$TMP/redstate" "$(rel_dir "$ORIG_PWD")" "$RC" "$TMP/redlog" "$TMP/argv")
  kind=${result%% *}
  record=${result#* }
  if [ "$kind" = none ]; then
    say "red: refused: the command ran no test (exit $RC); check the test selector"
    show_output
    exit 2
  fi
  if [ "$kind" = unverified ]; then
    say "red: refused: $record"
    show_output
    exit 1
  fi
  say "red: recorded $(rel "$record") (exit $RC, kind $kind)"
  if [ "$kind" = build ]; then
    say "red: the failure is a build or import error, not an assertion: add the minimal signature stub (--allow <path>) and run red again"
  elif [ "$kind" = runtime ]; then
    say "red: preserved a runtime/harness failure; it is not assertion evidence for the reported behavior"
  fi
  show_output
}

cmd_check() {
  local head base bl_arg= bl_head note= mode=affected f
  FAIL_N=0 NOT_RUN_N=0 WARN_N=0
  : >"$TMP/summary"
  : >"$TMP/details"
  head=$(current_head)
  if [ -f "$BASELINE" ]; then
    bl_arg=$BASELINE
    bl_head=$(py head "$BASELINE")
    if [ "$bl_head" = none ]; then
      base=$(empty_tree)
    elif git cat-file -e "$bl_head^{commit}" 2>/dev/null; then
      base=$bl_head
    else
      base=${head:-$(empty_tree)}
      note="baseline head $(short "$bl_head") not found; using HEAD"
    fi
  else
    base=${head:-$(empty_tree)}
    note="no baseline; using HEAD"
  fi
  if [ "$STRICT" -eq 1 ]; then mode=strict; fi

  py analyze "$ROOT" "$base" "$bl_arg" "$TMP"
  BASE_SCOPE_GLOBS=() SCOPE_GLOBS=() FROZEN_DELIVERY_CEILING=
  if [ -n "$bl_arg" ]; then
    py contract "$bl_arg" "$TMP"
    while IFS= read -r -d '' f; do BASE_SCOPE_GLOBS+=("$f"); done <"$TMP/frozen-scope"
    while IFS= read -r -d '' f; do REQUIRED_CHECKS+=("$f"); done <"$TMP/frozen-required_checks"
    while IFS= read -r -d '' f; do FORBID_PATTERNS+=("$f"); done <"$TMP/frozen-forbid_patterns"
    if [ -f "$TMP/frozen-delivery_ceiling" ]; then
      IFS= read -r FROZEN_DELIVERY_CEILING <"$TMP/frozen-delivery_ceiling" || true
    fi
  fi
  CHANGED=()
  while IFS= read -r -d '' f; do CHANGED+=("$f"); done <"$TMP/changed"

  out "# gate check: task=$SLUG base=$(short "$base") changed=${#CHANGED[@]} mode=$mode"
  if [ -z "$note" ]; then emit baseline PASS; else emit baseline NOT_RUN "$note"; fi
  check_hits placeholders "$TMP/placeholders"
  check_hits suppressions "$TMP/suppressions"
  check_hits go-file-lines "$TMP/go_file_lines"
  check_hits go-comments "$TMP/go_comments"
  check_hits web-ui-a11y "$TMP/web_ui_a11y"
  check_format
  check_lint
  check_tests
  check_red
  check_frozen
  check_scope
  check_forbid_patterns
  check_deletions
  check_worktrees
  check_requirements

  write_report
  say "# summary: $FAIL_N FAIL, $NOT_RUN_N NOT_RUN, $WARN_N WARN"
  say "# report: $(rel "$REPORT")"
  if [ "$FAIL_N" -gt 0 ]; then exit 1; fi
}

main() {
  if [ $# -eq 0 ]; then
    usage >&2
    exit 2
  fi
  CMD=$1
  shift
  case $CMD in
    -h | --help | help)
      usage
      exit 0
      ;;
    start | check | red) ;;
    *) die "unknown command: $CMD (try --help)" ;;
  esac
  TASK= FORCE=0 STRICT=0 MAX_FILES=20 SCOPE_FILE= REQUIRE_RED=0 DELIVERY_CEILING=
  ALLOW=()
  ALLOW_DELETE=() REQUIRED_CHECKS=()
  FROZEN=() FORBID_PATTERNS=()
  RED_CMD=()
  while [ $# -gt 0 ]; do
    case $1 in
      --task)
        [ $# -ge 2 ] || die "--task needs a value"
        TASK=$2
        shift 2
        ;;
      --task=*)
        TASK=${1#*=}
        shift
        ;;
      --force)
        [ "$CMD" = start ] || die "--force is only valid for start"
        FORCE=1
        shift
        ;;
      --strict)
        [ "$CMD" = check ] || die "--strict is only valid for check"
        STRICT=1
        shift
        ;;
      --max-files)
        [ "$CMD" = check ] || die "--max-files is only valid for check"
        [ $# -ge 2 ] || die "--max-files needs a value"
        MAX_FILES=$2
        shift 2
        ;;
      --scope)
        [ "$CMD" = start ] || [ "$CMD" = check ] || die "--scope is only valid for start/check"
        [ $# -ge 2 ] || die "--scope needs a file"
        SCOPE_FILE=$2
        shift 2
        ;;
      --require-check)
        [ "$CMD" = start ] || [ "$CMD" = check ] || die "--require-check is only valid for start/check"
        [ $# -ge 2 ] && [ -n "$2" ] || die "--require-check needs a name"
        REQUIRED_CHECKS+=("$2")
        shift 2
        ;;
      --allow-delete)
        [ "$CMD" = check ] || die "--allow-delete is only valid for check"
        [ $# -ge 2 ] && [ -n "$2" ] || die "--allow-delete needs a path"
        case $2 in /* | .. | ../* | */../* | */..) die "deletion path must stay inside the repo" ;; esac
        ALLOW_DELETE+=("${2#./}")
        shift 2
        ;;
      --frozen)
        [ "$CMD" = check ] || die "--frozen is only valid for check"
        [ $# -ge 2 ] || die "--frozen needs a path or glob"
        FROZEN+=("$2")
        shift 2
        ;;
      --frozen=*)
        [ "$CMD" = check ] || die "--frozen is only valid for check"
        FROZEN+=("${1#*=}")
        shift
        ;;
      --forbid-pattern)
        [ "$CMD" = start ] || [ "$CMD" = check ] || die "--forbid-pattern is only valid for start/check"
        [ $# -ge 2 ] && [ -n "$2" ] || die "--forbid-pattern needs a regex"
        FORBID_PATTERNS+=("$2")
        shift 2
        ;;
      --forbid-pattern=*)
        [ "$CMD" = start ] || [ "$CMD" = check ] || die "--forbid-pattern is only valid for start/check"
        [ -n "${1#*=}" ] || die "--forbid-pattern needs a regex"
        FORBID_PATTERNS+=("${1#*=}")
        shift
        ;;
      --delivery-ceiling)
        [ "$CMD" = start ] || [ "$CMD" = check ] || die "--delivery-ceiling is only valid for start/check"
        [ $# -ge 2 ] && [ -n "$2" ] || die "--delivery-ceiling needs a stage"
        case $2 in
          edit_only | commit | push | pr_open | pr_merge | deploy) DELIVERY_CEILING=$2 ;;
          *) die "invalid --delivery-ceiling: $2 (expected edit_only|commit|push|pr_open|pr_merge|deploy)" ;;
        esac
        shift 2
        ;;
      --delivery-ceiling=*)
        [ "$CMD" = start ] || [ "$CMD" = check ] || die "--delivery-ceiling is only valid for start/check"
        case ${1#*=} in
          edit_only | commit | push | pr_open | pr_merge | deploy) DELIVERY_CEILING=${1#*=} ;;
          *) die "invalid --delivery-ceiling: ${1#*=} (expected edit_only|commit|push|pr_open|pr_merge|deploy)" ;;
        esac
        shift
        ;;
      --allow)
        [ "$CMD" = red ] || die "--allow is only valid for red"
        [ $# -ge 2 ] || die "--allow needs a path"
        ALLOW+=("$2")
        shift 2
        ;;
      --require-red)
        [ "$CMD" = check ] || die "--require-red is only valid for check"
        REQUIRE_RED=1
        shift
        ;;
      --)
        [ "$CMD" = red ] || die "-- is only valid for red"
        shift
        RED_CMD=("$@")
        break
        ;;
      -h | --help)
        usage
        exit 0
        ;;
      *) die "unknown option: $1 (try --help)" ;;
    esac
  done
  if [ "$CMD" = red ] && [ ${#RED_CMD[@]} -eq 0 ]; then die "red needs a test command after --"; fi
  case $MAX_FILES in '' | *[!0-9]*) die "--max-files needs a non-negative integer" ;; esac
  have git || die "git not found on PATH"
  have python3 || die "python3 is required for baseline and diff parsing but was not found on PATH"
  ROOT=$(git rev-parse --show-toplevel 2>/dev/null) || die "not inside a git work tree"
  [ -n "$ROOT" ] || die "not inside a git work tree"
  if [ -n "$SCOPE_FILE" ]; then
    case $SCOPE_FILE in /*) ;; *) SCOPE_FILE=$PWD/$SCOPE_FILE ;; esac
    [ -f "$SCOPE_FILE" ] || die "scope file not found: $SCOPE_FILE"
  fi
  ORIG_PWD=$(pwd -P)
  cd "$ROOT"
  resolve_slug
  ARTDIR=$ROOT/.arc/artifacts/$SLUG
  BASELINE=$ARTDIR/baseline.json
  TMP=$(mktemp -d "${TMPDIR:-/tmp}/arc-gate.XXXXXX")
  trap 'rm -rf "$TMP"' EXIT
  "cmd_$CMD"
}

main "$@"
