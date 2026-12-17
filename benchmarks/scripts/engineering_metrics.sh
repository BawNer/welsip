#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
BENCH_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
cd "$BENCH_DIR"

TMPDIR="$(mktemp -d)"
trap 'rm -rf "$TMPDIR"' EXIT

TARGETS=(nethttp welsip_v1_0 welsip chi gin kratos)

printf "| Target | External Modules | Total Packages | Cold Build (s) | Binary Size (MB) | Stripped Size (MB) |\n"
printf "| --- | ---: | ---: | ---: | ---: | ---: |\n"

for t in "${TARGETS[@]}"; do
  ext_mods="$({ go list -f '{{if .Module}}{{.Module.Path}}{{end}}' -deps "./bins/$t" \
    | grep -v '^$' \
    | grep -v '^github.com/BawNer/welsip' \
    | grep -v '^github.com/BawNer/gwan' || true; } \
    | sort -u \
    | wc -l \
    | tr -d ' ')"

  total_pkgs="$(go list -deps "./bins/$t" | wc -l | tr -d ' ')"

  gocache="$TMPDIR/gocache-$t"
  mkdir -p "$gocache"
  bin_path="$TMPDIR/bin-$t"
  stripped_path="$TMPDIR/bin-$t-stripped"

  cold_sec="$(GOCACHE="$gocache" python3 -c '
import subprocess, time, sys
t0 = time.perf_counter()
subprocess.check_call(["go", "build", "-o", sys.argv[1], sys.argv[2]])
t1 = time.perf_counter()
print(f"{t1 - t0:.2f}")
' "$bin_path" "./bins/$t")"

  GOCACHE="$gocache" go build -ldflags="-s -w" -o "$stripped_path" "./bins/$t"

  size_mb="$(python3 -c 'import os, sys; print(f"{os.path.getsize(sys.argv[1]) / (1024 * 1024):.2f}")' "$bin_path")"
  stripped_mb="$(python3 -c 'import os, sys; print(f"{os.path.getsize(sys.argv[1]) / (1024 * 1024):.2f}")' "$stripped_path")"

  printf "| %s | %s | %s | %s | %s | %s |\n" \
    "$t" "$ext_mods" "$total_pkgs" "$cold_sec" "$size_mb" "$stripped_mb"
done
