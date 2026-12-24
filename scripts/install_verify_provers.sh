#!/usr/bin/env bash
# One-shot installer for L3 (Z3 SMT) + L4 (TLA+/TLC & optional Quint) provers + rebuilt Arc CLI.
# Usage: bash scripts/install_verify_provers.sh [--with-quint] [--skip-arc-build]
set -euo pipefail

root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
with_quint=0
skip_arc_build=0

for arg in "$@"; do
  case "$arg" in
    --with-quint) with_quint=1 ;;
    --skip-arc-build) skip_arc_build=1 ;;
    -h|--help)
      printf 'usage: bash scripts/install_verify_provers.sh [--with-quint] [--skip-arc-build]\n'
      exit 0
      ;;
    *)
      printf 'install_verify_provers.sh: unknown option %s\n' "$arg" >&2
      exit 2
      ;;
  esac
done

export PATH="/opt/homebrew/bin:${HOME}/.local/bin:${PATH}"
if [ -x "${HOME}/.local/bin/mise" ]; then
  eval "$("${HOME}/.local/bin/mise" activate bash)"
fi

bin_dir="${HOME}/.local/bin"
tla_dir="${HOME}/.local/share/tlaplus"
tla_jar="${tla_dir}/tla2tools.jar"
tla_url="https://github.com/tlaplus/tlaplus/releases/download/v1.8.0/tla2tools.jar"
mkdir -p -- "$bin_dir" "$tla_dir"

# 1. L3 Solver: Z3 SMT theorem prover
if command -v z3 >/dev/null 2>&1; then
  printf '[L3] z3 already installed: %s (%s)\n' "$(command -v z3)" "$(z3 --version | head -n 1)"
elif command -v brew >/dev/null 2>&1; then
  printf '[L3] installing z3 via Homebrew ...\n'
  brew install z3
  printf '[L3] z3 ready: %s\n' "$(z3 --version | head -n 1)"
else
  printf '[L3] ERROR: z3 not installed and Homebrew not found on PATH\n' >&2
  exit 1
fi

# 2. L4 Model Checker: TLA+ / TLC (tla2tools.jar + ~/.local/bin/tlc wrapper)
if ! command -v java >/dev/null 2>&1; then
  if command -v brew >/dev/null 2>&1; then
    printf '[L4] installing openjdk via Homebrew for TLC ...\n'
    brew install openjdk
  else
    printf '[L4] ERROR: java runtime required for TLC but not found on PATH\n' >&2
    exit 1
  fi
fi

if [ ! -s "$tla_jar" ]; then
  printf '[L4] downloading official TLA+ v1.8.0 tla2tools.jar -> %s ...\n' "$tla_jar"
  tmp_jar="${tla_jar}.tmp.$$"
  curl -fL --retry 3 --connect-timeout 15 -o "$tmp_jar" "$tla_url"
  mv -f -- "$tmp_jar" "$tla_jar"
fi

cat > "${bin_dir}/tlc" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail
jar="${TLA2TOOLS_JAR:-${HOME}/.local/share/tlaplus/tla2tools.jar}"
exec java -XX:+UseParallelGC -cp "$jar" tlc2.TLC "$@"
EOF
chmod +x "${bin_dir}/tlc"
printf '[L4] tlc wrapper ready: %s (jar: %s)\n' "${bin_dir}/tlc" "$tla_jar"

# 3. Optional Quint (.qnt) CLI via Vite+ global installer (vp install -g)
if [ "$with_quint" -eq 1 ]; then
  if command -v quint >/dev/null 2>&1; then
    printf '[L4] quint already installed: %s\n' "$(command -v quint)"
  elif command -v vp >/dev/null 2>&1; then
    printf '[L4] installing @informalsystems/quint via vp install -g ...\n'
    vp install -g @informalsystems/quint
  else
    printf '[L4] WARN: vp not found; skipping optional quint install\n' >&2
  fi
fi

# 4. Rebuild & publish ~/.local/bin/arc (including updated arc-verify Z3 + P1 differential engine)
if [ "$skip_arc_build" -eq 0 ]; then
  printf '[arc] rebuilding arc + arc-verify CLI ...\n'
  bash "${root}/scripts/install_arc.sh" "$bin_dir"
fi

printf 'OK: L3 (z3) + L4 (tlc) verification toolchain ready.\n'
