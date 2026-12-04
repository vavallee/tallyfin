#!/usr/bin/env bash
# Fails when a Go package the module builds or tests with has a licence that is
# not known to be compatible with GPL-3.0, or has none.
#
# Usage: licence-check.sh [module root]
set -euo pipefail

# Pinned; the checksum database verifies the module. Dependabot does not see it.
tool=github.com/google/go-licenses/v2@v2.0.1

# An allow-list, so a licence nobody has considered fails. Add one only if the
# FSF lists it as GPL-3.0 compatible. GPL-2.0-only and AGPL are left out.
allowed=0BSD,Apache-2.0,BSD-2-Clause,BSD-3-Clause,CC0-1.0,GPL-3.0,ISC,LGPL-2.1,LGPL-3.0,MIT,MIT-0,MPL-2.0,Unlicense,Zlib

cd "${1:-.}"
# integration: the integration tests' imports count too.
GOFLAGS="${GOFLAGS:-} -tags=integration" go run "$tool" check ./... --include_tests --allowed_licenses="$allowed"
echo "licences compatible with GPL-3.0"
