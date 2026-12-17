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
changed() { git diff --name-only --diff-filter=d "$base" HEAD -- "$@"; }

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
  make playwright PLAYWRIGHT_BROWSERS=chromium
  pnpm exec vitest run "${frontend[@]}"
fi
