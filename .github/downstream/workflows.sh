#!/usr/bin/env bash
# Disable the upstream Gitea workflows that do not apply to this repository:
# releases, bots, crons and caches made for go-gitea/gitea. Only the
# downstream workflows and the pull request checks stay enabled, so a workflow
# that upstream adds later is disabled too.
#
# Environment: GH_TOKEN (actions: write), GITHUB_REPOSITORY (owner/name).
set -euo pipefail

repo=${GITHUB_REPOSITORY:?}
keep='^\.github/workflows/(downstream-.*|files-changed|pull-compliance|pull-db-tests|pull-docker-dryrun|pull-e2e-tests)\.ya?ml$'

gh api --paginate "repos/$repo/actions/workflows" --jq '.workflows[] | select(.state == "active") | "\(.id) \(.path)"' |
  while read -r id path; do
    # workflows that GitHub runs itself (dependabot, code scanning) are not files
    [[ $path == .github/workflows/* ]] || continue
    [[ $path =~ $keep ]] && continue
    echo "disabling $path"
    gh api --method PUT "repos/$repo/actions/workflows/$id/disable"
  done
