#!/usr/bin/env bash
# Catch up with upstream Gitea: rebase the downstream branch on its main branch.
#
#   sync.sh rebase   fetch upstream main and its v* tags, rebase the branch on it
#   sync.sh sign     commit again, signed by the configured git identity, the
#                    downstream commits that it has not signed yet
#   sync.sh push     push upstream main, its v* tags and the rebased branch
#
# Environment: UPSTREAM (default https://github.com/go-gitea/gitea.git),
# REMOTE (default origin), BRANCH (default develop), SYNC_REPORT (optional
# file that receives the conflict report), GITHUB_OUTPUT (set by Actions).
#
# The whole script is a function so that the rebase, which may rewrite this
# file, cannot change the code being run.
main() {
  set -euo pipefail
  local upstream=${UPSTREAM:-https://github.com/go-gitea/gitea.git}
  local remote=${REMOTE:-origin}
  local branch=${BRANCH:-develop}

  case ${1:-} in
  rebase) rebase "$upstream" "$remote" "$branch" ;;
  sign) sign "$branch" ;;
  push) push "$remote" "$branch" ;;
  *)
    echo "usage: $0 rebase|sign|push" >&2
    return 2
    ;;
  esac
}

output() {
  echo "$1"
  if [[ -n ${GITHUB_OUTPUT:-} ]]; then echo "$1" >>"$GITHUB_OUTPUT"; fi
}

rebase() {
  local upstream=$1 remote=$2 branch=$3
  if [[ -n $(git status --porcelain --untracked-files=no) ]]; then
    echo "the working tree has changes, commit or stash them first" >&2
    return 1
  fi

  git fetch --quiet --no-tags --force "$upstream" '+refs/heads/main:refs/remotes/upstream/main' '+refs/tags/v*:refs/tags/v*'
  git fetch --quiet --no-tags "$remote" "+refs/heads/$branch:refs/remotes/$remote/$branch"

  git switch --quiet "$branch"
  if [[ $(git rev-parse HEAD) != $(git rev-parse "$remote/$branch") ]]; then
    echo "$branch differs from $remote/$branch, push or reset it first" >&2
    return 1
  fi
  # push replaces the remote branch only if it is still where the rebase started
  echo "$branch $(git rev-parse HEAD)" >"$(lease_file)"

  local base
  base=$(git merge-base HEAD upstream/main)
  if [[ $base == $(git rev-parse upstream/main) ]]; then
    echo "$branch is up to date with upstream main"
    output changed=false
    return 0
  fi

  echo "rebasing $(git rev-list --count "$base..HEAD") commits of $branch on $(git rev-list --count "$base..upstream/main") new upstream commits"
  if ! git rebase --quiet --onto upstream/main "$base"; then
    report "$branch" "$base"
    git rebase --abort
    rm -f "$(lease_file)"
    return 1
  fi
  output changed=true
}

report() {
  local branch=$1 base=$2 text
  text=$(
    echo "Rebasing \`$branch\` on upstream \`main\` ($(git rev-parse --short upstream/main)) stopped on a conflict."
    echo
    echo "Commit: \`$(git log -1 --format='%h %s' REBASE_HEAD)\`"
    echo
    echo "Conflicting files:"
    echo
    git diff --name-only --diff-filter=U | sed 's/^/- `/; s/$/`/'
    echo
    echo "To solve it locally:"
    echo
    echo '```'
    echo "git switch $branch && git pull --ff-only"
    echo "git fetch https://github.com/go-gitea/gitea.git main"
    echo "git rebase --onto FETCH_HEAD $(git rev-parse --short "$base")"
    echo "# solve, then: git push --force-with-lease origin $branch"
    echo '```'
  )
  echo "$text" >&2
  if [[ -n ${SYNC_REPORT:-} ]]; then echo "$text" >"$SYNC_REPORT"; fi
}

# unsigned_commits lists the downstream commits not committed and signed by email.
unsigned_commits() {
  local base=$1 email=$2
  git log --format='%G? %ce %h' "$base..HEAD" | awk -v email="$email" '!($1 ~ /^[GU]$/ && $2 == email)'
}

sign() {
  local branch=$1 base email
  if [[ ! -f $(lease_file) ]]; then
    echo "no rebase of $branch to sign, run: $0 rebase" >&2
    return 1
  fi
  git switch --quiet "$branch"
  base=$(git merge-base HEAD upstream/main)
  email=$(git config user.email)
  if [[ -z $(unsigned_commits "$base" "$email") ]]; then
    echo "the downstream commits of $branch are signed by $email"
    return 0
  fi
  echo "signing the $(git rev-list --count "$base..HEAD") downstream commits of $branch as $email"
  # the trees do not change, only the committer and the signature
  git rebase --quiet --force-rebase --gpg-sign "$base"
  if [[ -n $(unsigned_commits "$base" "$email") ]]; then
    echo "some commits are still not signed by $email:" >&2
    unsigned_commits "$base" "$email" >&2
    return 1
  fi
}

lease_file() {
  git rev-parse --git-path downstream-sync-lease
}

push() {
  local remote=$1 branch=$2 leased_branch start
  if ! read -r leased_branch start <"$(lease_file)" 2>/dev/null || [[ $leased_branch != "$branch" ]]; then
    echo "no rebase of $branch to push, run: $0 rebase" >&2
    return 1
  fi
  # main mirrors upstream: refused unless it fast-forwards. The branch is only
  # replaced if nobody pushed to it since the rebase started.
  git push --atomic \
    --force-with-lease="refs/heads/$branch:$start" \
    "$remote" \
    "refs/remotes/upstream/main:refs/heads/main" \
    "refs/heads/$branch:refs/heads/$branch" \
    '+refs/tags/v*:refs/tags/v*'
  rm -f "$(lease_file)"
}

main "$@"
exit
