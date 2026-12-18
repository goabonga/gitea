#!/usr/bin/env bash
# Catch up with upstream Gitea: merge its main branch into the downstream branch.
#
#   sync.sh merge   fetch upstream main and its v* tags, merge it into the branch
#   sync.sh sign    commit the merge again, as and signed by the configured git
#                   identity, unless it already is
#   sync.sh push    push upstream main, its v* tags and the branch
#
# The merge commit is named as a Conventional Commit, "fix(upstream): catch up
# with go-gitea <commit>", so that multicz, which only reads the first-parent
# history, makes one patch release of each catch-up.
#
# Environment: UPSTREAM (default https://github.com/go-gitea/gitea.git),
# REMOTE (default origin), BRANCH (default develop), SYNC_REPORT (optional
# file that receives the conflict report), GITHUB_OUTPUT (set by Actions).
#
# The whole script is a function so that the merge, which may change this
# file, cannot change the code being run.
main() {
  set -euo pipefail
  local upstream=${UPSTREAM:-https://github.com/go-gitea/gitea.git}
  local remote=${REMOTE:-origin}
  local branch=${BRANCH:-develop}

  case ${1:-} in
  merge) merge "$upstream" "$remote" "$branch" ;;
  sign) sign "$branch" ;;
  push) push "$remote" "$branch" ;;
  *)
    echo "usage: $0 merge|sign|push" >&2
    return 2
    ;;
  esac
}

output() {
  echo "$1"
  if [[ -n ${GITHUB_OUTPUT:-} ]]; then echo "$1" >>"$GITHUB_OUTPUT"; fi
}

# start_file records where the branch was when the merge started.
start_file() {
  git rev-parse --git-path downstream-sync-start
}

started() {
  local branch=$1 started_branch start
  if ! read -r started_branch start <"$(start_file)" 2>/dev/null || [[ $started_branch != "$branch" ]]; then
    echo "no merge of $branch in progress, run: $0 merge" >&2
    return 1
  fi
  echo "$start"
}

merge() {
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
  echo "$branch $(git rev-parse HEAD)" >"$(start_file)"

  if git merge-base --is-ancestor upstream/main HEAD; then
    echo "$branch is up to date with upstream main"
    output changed=false
    return 0
  fi

  local count short
  count=$(git rev-list --count HEAD..upstream/main)
  short=$(git rev-parse --short upstream/main)
  echo "merging $count new upstream commits into $branch"
  # --no-ff: a catch-up is always one commit on the first-parent history
  if ! git merge --quiet --no-ff --no-edit upstream/main \
    -m "fix(upstream): catch up with go-gitea $short" \
    -m "Merge the $count new commits of go-gitea main, up to $(git rev-parse upstream/main)."; then
    report "$branch" "$short"
    git merge --abort
    rm -f "$(start_file)"
    return 1
  fi
  output changed=true
}

report() {
  local branch=$1 short=$2 text
  text=$(
    echo "Merging upstream \`main\` ($short) into \`$branch\` stopped on a conflict."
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
    echo "git merge --no-ff FETCH_HEAD -m \"fix(upstream): catch up with go-gitea $short\""
    echo "# solve, then: git commit && git push origin $branch"
    echo '```'
  )
  echo "$text" >&2
  if [[ -n ${SYNC_REPORT:-} ]]; then echo "$text" >"$SYNC_REPORT"; fi
}

# unsigned_commits lists the commits of the merge not committed and signed by email.
unsigned_commits() {
  local start=$1 email=$2
  git log --first-parent --format='%G? %ce %h' "$start..HEAD" | awk -v email="$email" '!($1 ~ /^[GU]$/ && $2 == email)'
}

sign() {
  local branch=$1 start email
  start=$(started "$branch")
  git switch --quiet "$branch"
  email=$(git config user.email)
  if [[ -z $(unsigned_commits "$start" "$email") ]]; then
    echo "nothing to sign on $branch"
    return 0
  fi
  echo "signing the merge of $branch as $email"
  # the tree and the parents do not change, only the author, committer and signature
  git commit --quiet --amend --no-edit --reset-author --gpg-sign
  if [[ -n $(unsigned_commits "$start" "$email") ]]; then
    echo "some commits are still not signed by $email:" >&2
    unsigned_commits "$start" "$email" >&2
    return 1
  fi
}

push() {
  local remote=$1 branch=$2
  started "$branch" >/dev/null
  # main mirrors upstream and the branch only moves forward: a push that does
  # not fast-forward, such as one racing a concurrent push, is refused whole.
  git push --atomic "$remote" \
    "refs/remotes/upstream/main:refs/heads/main" \
    "refs/heads/$branch:refs/heads/$branch" \
    '+refs/tags/v*:refs/tags/v*'
  rm -f "$(start_file)"
}

main "$@"
exit
