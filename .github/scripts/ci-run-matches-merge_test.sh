#!/usr/bin/env bash
# Tests ci-run-matches-merge.sh with a fake `gh` on PATH returning canned API payloads.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
d="$(mktemp -d)"
trap 'find "$d" -mindepth 1 -delete; rmdir "$d"' EXIT
mkdir "$d/bin"
# The fake serves $FIXTURES files by API path and applies --jq like gh does (raw output).
cat >"$d/bin/gh" <<'GH'
#!/usr/bin/env bash
path="" q=""
while [ $# -gt 0 ]; do
  case "$1" in
    --jq) q="$2"; shift ;;
    repos/*) path="${1%%\?*}" ;;
  esac
  shift
done
case "$path" in
  repos/o/r) f="$FIXTURES/repo.json" ;;
  repos/o/r/commits/*/pulls) f="$FIXTURES/pulls.json" ;;
  repos/o/r/commits/*) f="$FIXTURES/commit.json" ;;
  repos/o/r/actions/runs/*/jobs) id="${path#repos/o/r/actions/runs/}"; id="${id%/jobs}"
    f="$FIXTURES/jobs-$id.json"; [ -e "$f" ] || f="$FIXTURES/jobs.json" ;;
  repos/o/r/actions/runs/*) f="$FIXTURES/run-${path#repos/o/r/actions/runs/}.json" ;;
  repos/o/r/actions/jobs/*/logs) id="${path#repos/o/r/actions/jobs/}"; f="$FIXTURES/log-${id%/logs}.txt" ;;
  *) exit 1 ;;
esac
[ -e "$f" ] || exit 1
if [ -n "$q" ]; then jq -r "$q" <"$f"; else cat "$f"; fi
GH
chmod +x "$d/bin/gh"
export FIXTURES="$d"
h40() { printf "%040d" 0 | tr 0 "$1"; }
P1="$(h40 a)" P2="$(h40 b)" M="$(h40 e)" OTHER="$(h40 c)" OLD="$(h40 9)"
echo '{"id":100}' >"$d/repo.json"
commit() { printf '{"sha":"%s","parents":[%s]}\n' $M "$1" >"$d/commit.json"; }
commit "{\"sha\":\"$P1\"},{\"sha\":\"$P2\"}"
# cp N BASE_REF STATE MERGED_AT MERGE_SHA HEAD_SHA: one commit-to-PR API entry
cp() { printf '{"number":%s,"state":"%s","merged_at":%s,"merge_commit_sha":"%s","head":{"sha":"%s"},"base":{"ref":"%s"}}' "$1" "$4" "$5" "$6" "$7" "$2"; }
good_cp() { cp 7 master x closed '"2026-01-01T00:00:00Z"' $M $P2; }
pulls() { printf '[%s]\n' "$1" >"$d/pulls.json"; }
pulls "$(good_cp)"
# The real API's runs of merged PRs list no pull_requests (#1804), so the good run has none.
GOOD="{\"id\":1,\"event\":\"pull_request\",\"path\":\".github/workflows/ci.yml\",\"status\":\"completed\",\"conclusion\":\"success\",\"head_sha\":\"$P2\",\"pull_requests\":[],\"repository\":{\"id\":100},\"head_repository\":{\"id\":100}}"
run() { jq -c "$2" <<<"$GOOD" >"$d/run-$1.json"; } # run NAME JQ_EDIT
run good .
run nokey 'del(.pull_requests)'
run otherrun ".head_sha = \"$OTHER\""
run push '.event = "push"'
run failed '.conclusion = "failure"'
run running '.status = "in_progress" | .conclusion = null'
run otherwf '.path = ".github/workflows/release.yml"'
run fork '.head_repository.id = 999'
run nohead 'del(.head_repository)'
run otherrepo '.repository.id = 999'
# Required jobs and their checkout logs.
printf '# comment\n\nBuild & test (default)\nTest shard (default 0)\n' >"$d/expected.txt"
jobs() { printf '{"jobs":[%s]}\n' "$2" >"$d/jobs$1.json"; } # jobs SUFFIX ENTRIES
job() { printf '{"id":%s,"name":"%s"}' "$1" "$2"; }
jobs "" "$(job 11 'Build & test (default)'),$(job 12 'Test shard (default 0)'),$(job 13 'Chrome extension')"
co() { printf '2026-01-01T00:00:00.0000000Z HEAD is now at 1234abc Merge %s into %s\n' "$1" "$2"; } # co HEAD BASE
log() { # log JOB_ID LINE...
  local f="$d/log-$1.txt"; shift
  { echo "2026-01-01T00:00:00.0000000Z ##[group]Checking out the ref"; printf '%s\n' "$@"; echo "2026-01-01T00:00:01.0000000Z ok"; } >"$f"
}
good_logs() { log 11 "$(co $P2 $P1)"; log 12 "$(co $P2 $P1)"; }
good_logs

fail=0
t() { # name run subject want
  local got=1
  PATH="$d/bin:$PATH" bash "$here/ci-run-matches-merge.sh" o/r "$2" master $P2 "$3" $M "$d/expected.txt" >/dev/null && got=0
  if [ "$got" = "$4" ]; then echo "ok    $1"; else echo "FAIL  $1 (exit $got, want $4)"; fail=1; fi
}
S='Merge pull request #7 from fork/branch'
out="$(PATH="$d/bin:$PATH" bash "$here/ci-run-matches-merge.sh" o/r good master $P2 "$S" $M "$d/expected.txt" || true)"
if [ "$out" = 7 ]; then echo "ok    the right run is accepted and prints the PR number"; else echo "FAIL  the right run printed '$out', want 7"; fail=1; fi

# The run's identity.
t "a run with empty pull_requests (as for every merged PR) is accepted" good "$S" 0
t "a run with no pull_requests key is accepted" nokey "$S" 0
t "a run whose head_sha is not the second parent is rejected" otherrun "$S" 1
t "a non pull_request event is rejected" push "$S" 1
t "a failed run is rejected" failed "$S" 1
t "an unfinished run is rejected" running "$S" 1
t "a run of another workflow is rejected" otherwf "$S" 1
t "a run from a fork's head is rejected" fork "$S" 1
t "a run with no head repository is rejected" nohead "$S" 1
t "a run in another repository is rejected" otherrepo "$S" 1
t "gh failing is rejected" nosuch "$S" 1

# What the run tested: the checkout logs of the required jobs.
log 11 "$(co $P2 $OLD)"; log 12 "$(co $P2 $OLD)"
t "a run against an older base (master moved after the run) is rejected" good "$S" 1
log 11 "$(co $P2 $OTHER)"; log 12 "$(co $P2 $OTHER)"
t "a run against another base (another branch, a retargeted PR) is rejected" good "$S" 1
good_logs; log 12 "$(co $P2 $OLD)"
t "one required job against another base is rejected" good "$S" 1
good_logs; log 11 "$(co $OTHER $P1)"
t "a log naming the right base with another head is rejected" good "$S" 1
good_logs; log 11 "$(co $P2 $P1)" "$(co $P2 $OLD)"
t "a log with a second, different merge checkout is rejected" good "$S" 1
good_logs; log 11 "$(co $P2 $P1)" "$(co $P2 $P1)"
t "the same merge checkout twice is accepted" good "$S" 0
good_logs; log 11 "2026-01-01T00:00:00.0000000Z HEAD is now at 1234abc fix: something"
t "a log with no merge checkout is rejected" good "$S" 1
good_logs; log 11 "$(co ${P2:0:12} $P1)"
t "a log with a shortened head is rejected" good "$S" 1
good_logs; rm "$d/log-12.txt"
t "an unreadable log is rejected" good "$S" 1
good_logs
jobs -good "$(job 11 'Build & test (default)')"
t "a run missing a required job is rejected" good "$S" 1
jobs -good "$(job 11 'Build & test (default)'),$(job 12 'Test shard (default 0)'),$(job 14 'Test shard (default 0)')"
log 14 "$(co $P2 $P1)"
t "two jobs with one required name are rejected" good "$S" 1
echo 'not json' >"$d/jobs-good.json"
t "a malformed jobs payload is rejected" good "$S" 1
rm "$d/jobs-good.json"

# The merge commit's parents come from the API.
commit "{\"sha\":\"$P2\"}"
t "a merge commit with one parent is rejected" good "$S" 1
commit "{\"sha\":\"$P1\"},{\"sha\":\"$OTHER\"}"
t "a merge commit whose second parent is not P2 is rejected" good "$S" 1
rm "$d/commit.json"
t "failing commit API call is rejected" good "$S" 1
commit "{\"sha\":\"$P1\"},{\"sha\":\"$P2\"}"

# The merged PR comes from the commit-to-PR API, not from the (editable) subject.
t "an edited subject of another form is bound to the API's PR: accepted" good 'Merge branch x into master' 0
t "subject number != API number is rejected" good 'Merge pull request #8 from fork/branch' 1
pulls ''
t "API returning no PR is rejected" good "$S" 1
pulls "$(good_cp),$(cp 8 master x closed '"2026-01-01T00:00:00Z"' $M $P2)"
t "two candidate PRs are rejected" good "$S" 1
pulls "$(cp 7 master x closed '"2026-01-01T00:00:00Z"' other $P2)"
t "a PR whose merge_commit_sha is another commit is rejected" good "$S" 1
pulls "$(cp 7 release/1 x closed '"2026-01-01T00:00:00Z"' $M $P2)"
t "a PR into another branch is rejected" good "$S" 1
pulls "$(cp 7 master x open null $M $P2)"
t "an unmerged PR is rejected" good "$S" 1
pulls "$(cp 7 master x closed null $M $P2)"
t "a closed but unmerged PR is rejected" good "$S" 1
pulls "$(cp 7 master x closed '"2026-01-01T00:00:00Z"' $M $OTHER)"
t "a PR whose head is not the second parent is rejected" good "$S" 1
pulls "$(good_cp),$(cp 8 release/1 x closed '"2026-01-01T00:00:00Z"' $M $P2)"
t "a second PR into another branch does not count: accepted" good "$S" 0
echo 'not json' >"$d/pulls.json"
t "malformed API payload is rejected" good "$S" 1
rm "$d/pulls.json"
t "failing commit-to-PR API call is rejected" good "$S" 1
pulls "$(good_cp)"

# Empty arguments. No second parent (squash/rebase landing): the release never calls this
# script (it only runs for a commit with ^2); an empty P2 or SHA must still be rejected here.
a() { # name want args...
  local name="$1" want="$2" got=1; shift 2
  PATH="$d/bin:$PATH" bash "$here/ci-run-matches-merge.sh" "$@" >/dev/null && got=0
  if [ "$got" = "$want" ]; then echo "ok    $name"; else echo "FAIL  $name (exit $got, want $want)"; fail=1; fi
}
a "empty second parent is rejected" 1 o/r good master "" "$S" $M "$d/expected.txt"
a "empty merge sha is rejected" 1 o/r good master $P2 "$S" "" "$d/expected.txt"
a "a missing job list is rejected" 1 o/r good master $P2 "$S" $M
a "an unreadable job list is rejected" 1 o/r good master $P2 "$S" $M "$d/nosuch.txt"
printf '# only a comment\n\n' >"$d/empty.txt"
a "an empty job list is rejected" 1 o/r good master $P2 "$S" $M "$d/empty.txt"
exit $fail
