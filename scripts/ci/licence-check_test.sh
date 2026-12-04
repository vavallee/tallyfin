#!/usr/bin/env bash
# Tests for licence-check.sh, over throwaway modules that depend on a module
# carrying the licence under test. The first run downloads the checking tool.
set -euo pipefail

script="$(cd "$(dirname "$0")" && pwd)/licence-check.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
failed=0

mit='MIT License

Copyright (c) 2026 Synthetic

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.'

# The advertising clause makes the four-clause BSD licence incompatible with
# the GPL.
bsd4='Copyright (c) 2026 Synthetic. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:
1. Redistributions of source code must retain the above copyright
   notice, this list of conditions and the following disclaimer.
2. Redistributions in binary form must reproduce the above copyright
   notice, this list of conditions and the following disclaimer in the
   documentation and/or other materials provided with the distribution.
3. All advertising materials mentioning features or use of this software
   must display the following acknowledgement:
   This product includes software developed by the organization.
4. Neither the name of the organization nor the
   names of its contributors may be used to endorse or promote products
   derived from this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDER "AS IS" AND ANY EXPRESS OR
IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED WARRANTIES OF
MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO
EVENT SHALL THE COPYRIGHT HOLDER BE LIABLE FOR ANY DIRECT, INDIRECT,
INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR
PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF
LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE,
EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.'

# check <want status> <name> <dependency's LICENSE, empty for none> [file]
check() {
  local want=$1 name=$2 text=$3 got=0 out dir="$work/$2"
  mkdir -p "$dir/dep"
  printf 'module example.invalid/main\n\ngo 1.26\n\nrequire example.invalid/dep v0.0.0\n\nreplace example.invalid/dep => ./dep\n' >"$dir/go.mod"
  printf '%s\n' "$mit" >"$dir/LICENSE"
  printf 'package main\n\nfunc main() {}\n' >"$dir/main.go"
  # Imported by the program, or by its tests only.
  printf 'package main\n\nimport _ "example.invalid/dep"\n' >"$dir/${4:-uses}.go"
  printf 'module example.invalid/dep\n\ngo 1.26\n' >"$dir/dep/go.mod"
  printf 'package dep\n' >"$dir/dep/dep.go"
  [ -z "$text" ] || printf '%s\n' "$text" >"$dir/dep/LICENSE"
  out=$(bash "$script" "$dir" 2>&1) || got=1
  if [ "$got" != "$want" ]; then
    echo "FAIL: $name: exit $got, want $want: $out"
    failed=1
  fi
  if [ "$want" = 1 ] && ! grep -q 'example.invalid/dep' <<<"$out"; then
    echo "FAIL: $name: the dependency is not named: $out"
    failed=1
  fi
}

check 0 compatible "$mit"
check 1 incompatible "$bsd4"
check 1 unlicensed ''
check 1 incompatible-in-tests-only "$bsd4" uses_test

[ "$failed" = 0 ] && echo "ok: licence-check"
exit "$failed"
