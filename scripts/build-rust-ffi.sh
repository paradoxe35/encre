#!/usr/bin/env bash
# Build the Rust FFI static library, or with --test run its tests the same way.
# Usage: build-rust-ffi.sh [--test] [target-triple]
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root/rust-ffi"

command=build
if [ "${1:-}" = "--test" ]; then
  command=test
  shift
fi
target="${1:-}"
cargo_args=("$command" --release)
if [ -n "$target" ]; then
  cargo_args+=(--target "$target")
  out_dir="target/$target/release"
else
  out_dir="target/release"
fi

# ggml clears the static lib prefix on WIN32 and installs ggml.a, but rustc looks for libggml.a in
# out/lib; newer toolchains may also leave it elsewhere under out or name it .lib. Each archive is
# listed, and copied into out/lib under the name rustc wants.
# Cargo before 1.100 kept build-script output in build/<crate>-<hash>/out, later in build/<crate>/<hash>/out.
native_out_dirs() {
  shopt -s nullglob
  local dirs=("$out_dir"/build/transcribe-cpp-sys-*/out "$out_dir"/build/transcribe-cpp-sys/*/out)
  shopt -u nullglob
  printf '%s\n' "${dirs[@]}"
}

normalize_native_archives() {
  local out archive name base
  for out in $(native_out_dirs); do
    [ -d "$out" ] || continue
    mkdir -p "$out/lib"
    while IFS= read -r archive; do
      echo "  found $archive"
      name="$(basename "$archive")"
      base="${name%.*}"
      base="${base#lib}"
      if [ "$archive" != "$out/lib/lib$base.a" ]; then
        cp -f "$archive" "$out/lib/lib$base.a"
        echo "  aliased $name -> lib/lib$base.a"
      fi
    done < <(find "$out" -type f \( -name '*.a' -o -name '*.lib' \) 2>/dev/null)
  done
}

if cargo "${cargo_args[@]}"; then
  exit 0
fi

# The retry reuses the cached build-script output, so nothing native is rebuilt.
echo "Rust build failed; normalizing native archive names and retrying..."
normalize_native_archives
if cargo "${cargo_args[@]}"; then
  exit 0
fi

# What the native build said and left, so a failure here can be read from the CI log.
for out in $(native_out_dirs); do
  build="$(dirname "$out")"
  echo "== $build/output"
  grep -E '^cargo:' "$build/output" 2>/dev/null
  echo "== archives and libraries under $build"
  find "$build" -type f \( -name '*.a' -o -name '*.lib' -o -name '*.dll' \) 2>/dev/null | head -40
  echo "== stderr"
  tail -40 "$build/stderr" 2>/dev/null
done
exit 1
