#!/usr/bin/env bash
# usage: ci-run-matches-merge.sh REPO RUN_ID BRANCH P2 SUBJECT SHA EXPECTED_FILE
# Exit 0 only when that CI run tested exactly the tree of the merge commit SHA
# now being released, and print the number of the PR that GitHub says produced
# SHA. The merged PR comes from the API (repos/REPO/commits/SHA/pulls), never
# from the subject, which the merger can edit: exactly one PR must be closed and
# merged, have merge_commit_sha == SHA, base.ref == BRANCH and head.sha == P2.
# If SUBJECT has the form "Merge pull request #N ..." then N must equal that
# PR's number. SHA must have exactly two parents, the second being P2; call the
# first P1 (the commit the PR was merged into).
# The run must be a completed, successful run of .github/workflows/ci.yml, event
# pull_request, head_sha P2, in this repository and from a head in this
# repository (a fork's run is never accepted). Every job named in EXPECTED_FILE
# (ci-expected-shards.txt) must be in the run, and each one's log must show the
# checkout of GitHub's test merge commit "Merge P2 into P1" and of no other
# merge commit. That proves the run tested P2 merged into P1, which is SHA's
# tree; a run against another base (an older master, another branch, a PR that
# was retargeted after its run) names another commit and is rejected.
# The run's pull_requests[] is not used: GitHub returns it empty once the PR is
# merged (#1804).
# A missing field, a failed or malformed API call, zero or several candidate
# PRs, a number mismatch, an unreadable log or an empty argument exits 1 (fail
# closed: the release then runs its own tests).
set -uo pipefail
repo="$1" id="$2" branch="$3" p2="$4" subject="$5" sha="${6:-}" list="${7:-}"
[ -n "$p2" ] && [ -n "$sha" ] && [ -n "$list" ] || exit 1
parents="$(gh api "repos/$repo/commits/$sha" 2>/dev/null | jq -re \
  'if (.parents | length) == 2 then [.parents[].sha] | join(" ") else empty end' 2>/dev/null)" || exit 1
read -r p1 q2 <<<"$parents"
[ -n "$p1" ] && [ "$q2" = "$p2" ] || exit 1
cands="$(gh api "repos/$repo/commits/$sha/pulls" 2>/dev/null | jq -ce \
  --arg sha "$sha" --arg branch "$branch" --arg p2 "$p2" '
  [.[] | select(.state == "closed" and .merged_at != null and .merge_commit_sha == $sha
                and .base.ref == $branch and .head.sha == $p2) | .number]' 2>/dev/null)" || exit 1
num="$(jq -ce 'if length == 1 then .[0] else empty end' <<<"$cands")" || exit 1
[[ "$num" =~ ^[0-9]+$ ]] || exit 1
if [[ "$subject" =~ ^Merge\ pull\ request\ \#([0-9]+)([[:space:]]|$) ]]; then
  [ "${BASH_REMATCH[1]}" = "$num" ] || exit 1
fi
repo_id="$(gh api "repos/$repo" --jq .id 2>/dev/null)" || exit 1
[[ "$repo_id" =~ ^[0-9]+$ ]] || exit 1
gh api "repos/$repo/actions/runs/$id" 2>/dev/null | jq -e --arg p2 "$p2" --argjson rid "$repo_id" '
  .event == "pull_request" and .path == ".github/workflows/ci.yml"
  and .status == "completed" and .conclusion == "success" and .head_sha == $p2
  and .repository.id == $rid and .head_repository.id == $rid
' >/dev/null || exit 1
names="$(grep -vE '^[[:space:]]*(#|$)' "$list" 2>/dev/null)" || exit 1
jobs="$(gh api --paginate "repos/$repo/actions/runs/$id/jobs?per_page=100" --jq '.jobs[] | [.name, .id] | @tsv' 2>/dev/null)" || exit 1
want="$p2 into $p1"
while IFS= read -r name; do
  jid="$(awk -F'\t' -v n="$name" '$1 == n { print $2 }' <<<"$jobs")"
  [[ "$jid" =~ ^[0-9]+$ ]] || exit 1 # missing, or several jobs of that name
  log="$(gh api "repos/$repo/actions/jobs/$jid/logs" 2>/dev/null)" || exit 1
  got="$(grep -oE 'HEAD is now at [0-9a-f]+ Merge [0-9a-f]{40} into [0-9a-f]{40}' <<<"$log" | sed 's/.* Merge //' | sort -u)"
  [ "$got" = "$want" ] || exit 1
done <<<"$names"
echo "$num"
