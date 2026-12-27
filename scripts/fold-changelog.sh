#!/usr/bin/env bash
# fold-changelog.sh — collect or fold changelog.d/*.md fragments into CHANGELOG.md.
#
# Usage:
#   scripts/fold-changelog.sh --extract [DIR]
#       Print all non-empty fragment entries from DIR (default: changelog.d),
#       ignoring README.md. Exits 0 even when DIR does not exist or is empty.
#   scripts/fold-changelog.sh --apply [CHANGELOG.md [DIR]]
#       Insert all fragments from DIR right after "## [Unreleased]" in
#       CHANGELOG.md and remove the folded fragment files.
set -euo pipefail

mode="${1:-}"
case "$mode" in
  --extract)
    dir="${2:-changelog.d}"
    [ -d "$dir" ] || exit 0
    shopt -s nullglob
    files=("$dir"/*.md)
    [ "${#files[@]}" -gt 0 ] || exit 0
    for f in "${files[@]}"; do
      base="$(basename "$f")"
      [ "$base" = "README.md" ] && continue
      # Emit non-empty fragments with a trailing newline.
      if [ -s "$f" ]; then
        cat "$f"
        # Ensure newline termination between fragments.
        tail -c 1 "$f" | read -r _ || echo ""
      fi
    done
    ;;
  --apply)
    changelog="${2:-CHANGELOG.md}"
    dir="${3:-changelog.d}"
    entries="$("$0" --extract "$dir")"
    [ -n "$entries" ] || exit 0
    tmp="$(mktemp "${changelog}.tmp.XXXXXX")"
    frag_tmp="$(mktemp "${changelog}.frag.XXXXXX")"
    trap 'rm -f "$tmp" "$frag_tmp"' EXIT
    printf '%s\n' "$entries" > "$frag_tmp"
    awk -v fragfile="$frag_tmp" '
      !done && /^## \[Unreleased\]/ {
        print
        print ""
        while ((getline line < fragfile) > 0) print line
        close(fragfile)
        done = 1
        next
      }
      { print }
    ' "$changelog" > "$tmp"
    mv "$tmp" "$changelog"
    rm -f "$frag_tmp"
    trap - EXIT
    shopt -s nullglob
    for f in "$dir"/*.md; do
      [ "$(basename "$f")" = "README.md" ] && continue
      rm -f "$f"
    done
    ;;
  *)
    echo "usage: $0 --extract [DIR] | --apply [CHANGELOG.md [DIR]]" >&2
    exit 2
    ;;
esac
