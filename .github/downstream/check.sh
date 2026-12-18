#!/usr/bin/env bash
# Check the downstream changes after a rebase on upstream Gitea.
#
#   check.sh [base]   base defaults to upstream/main
#
# Builds and lints everything, then runs the tests that the downstream commits
# (base..HEAD) touch: the Go packages they change, the integration tests
# defined in the files they change and the frontend test files they change.
# Upstream Gitea runs its whole test suite on its own commits.
set -euo pipefail

base=${1:-upstream/main}
# in CI the Gitea tests need their database named
export GITEA_TEST_DATABASE=${GITEA_TEST_DATABASE:-sqlite}
changed() { git diff --name-only --diff-filter=d "$base" HEAD -- "$@"; }

# in CI lint-go also lints the "bindata" code, which embeds generated files
TAGS=bindata make generate-go
make lint-go lint-frontend
make build

mapfile -t packages < <(changed '*.go' | grep -v '^tests/' | xargs -r -n1 dirname | sort -u | sed 's|^|./|')
if ((${#packages[@]})); then
  go test -tags "${TAGS:-}" "${packages[@]}"
fi

mapfile -t integration < <(changed 'tests/integration/*_test.go' | xargs -r grep -ho '^func Test[A-Za-z0-9_]*(t \*testing.T)' | sed 's/^func \(Test[A-Za-z0-9_]*\).*/\1/' | sort -u)
if ((${#integration[@]})); then
  make "test-integration#$(
    IFS='|'
    echo "${integration[*]}"
  )"
fi

mapfile -t frontend < <(changed 'web_src/*.test.ts')
if ((${#frontend[@]})); then
  # vitest runs the browser tests in every browser of PLAYWRIGHT_BROWSERS
  export PLAYWRIGHT_BROWSERS=chromium
  make playwright
  pnpm exec vitest run "${frontend[@]}"
fi
