#!/usr/bin/env bash
# Runs the release's test gate on this machine and records the result on the
# tested commit, so release.yml does not run the tests again.
#
#   scripts/release-local.sh            test HEAD, push it, record the result
#   scripts/release-local.sh --release  the same, then merge its pull request,
#                                       which publishes a release at once
#
# The record holds only for exactly this tree: the branch must contain
# origin/master, so that the squash merge has the tree that was tested.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

release=""
[ "${1:-}" = --release ] && release=1

branch=$(git rev-parse --abbrev-ref HEAD)
[ "$branch" != master ] && [ "$branch" != HEAD ] || { echo "run this on a branch, not $branch" >&2; exit 1; }
[ -z "$(git status --porcelain)" ] || { echo "commit or set aside your changes first: only a commit can be recorded" >&2; exit 1; }
git fetch -q origin master
git merge-base --is-ancestor origin/master HEAD || { echo "merge origin/master into $branch first" >&2; exit 1; }
sha=$(git rev-parse HEAD)

echo "== root module"
go vet ./...
go test -timeout 45m ./...
echo "== frontend"
(cd wails-app/frontend && npm ci --silent && npm test -- --run && npm run build)
echo "== desktop app"
(cd wails-app && go vet ./... && go test -timeout 45m ./... && go build -o /dev/null ./...)
# npm rewrites this stamp; it is not part of what was tested.
git checkout -q -- wails-app/frontend/package.json.md5

[ -z "$(git status --porcelain)" ] && [ "$(git rev-parse HEAD)" = "$sha" ] || { echo "the tree changed while testing: nothing recorded" >&2; exit 1; }
git push -q -u origin "$branch"
repo=$(gh repo view --json nameWithOwner --jq .nameWithOwner)
gh api -X POST "repos/$repo/statuses/$sha" -f state=success -f context=local-tests \
  -f description="passed on $(uname -s) $(uname -m)" >/dev/null
echo "recorded local-tests on $sha"

if [ -n "$release" ]; then
  gh pr view "$branch" >/dev/null 2>&1 || gh pr create --fill --base master --head "$branch"
  # The one check the repository requires even of an admin (a ruleset on
  # master); a few minutes. The others are not waited for.
  until gh pr checks "$branch" --required >/dev/null 2>&1; do
    if gh pr checks "$branch" --required 2>/dev/null | grep -qE "[[:space:]]fail[[:space:]]"; then
      echo "the required check failed: not merged" >&2
      exit 1
    fi
    sleep 20
  done
  gh pr merge "$branch" --squash --admin
  echo "merged: the release workflow is publishing it"
fi
