#!/usr/bin/env bash
# The archtest allowlist and the table of where today's packages stand only
# shrink: fail when this branch adds an entry to allowlist.txt, or adds or
# changes a row in layers_test.go, against its merge base. Deleting is fine,
# and so is changing a comment.
# Usage: archtest-shrinks.sh <base ref>
set -euo pipefail

base=$(git merge-base "$1" HEAD)
dir=backend/internal/archtest
fail=0

# entries: allowlist lines without comments or extra spaces.
entries() { sed 's/#.*//' | tr -s ' \t' ' ' | sed 's/^ //; s/ $//' | grep -v '^$' | sort -u || true; }
# rows: quoted package paths in layers_test.go, without comments or spaces,
# so gofmt lining the table up again after a deletion is not a change.
rows() { sed 's#//.*##' | grep -E '^[[:space:]]*"(internal|cmd)/' | tr -d ' \t' | sort -u || true; }

added() { # file, filter
  git cat-file -e "$base:$1" 2>/dev/null || return 0 # new file: nothing to compare with
  comm -13 <(git show "$base:$1" | $2) <(git show "HEAD:$1" | $2)
}

new=$(added "$dir/allowlist.txt" entries)
if [ -n "$new" ]; then
  echo "$new"
  echo "::error file=$dir/allowlist.txt::allowlist.txt only shrinks, and this PR adds the entries above. Fix the import instead of listing it (docs/architecture.md)."
  fail=1
fi

new=$(added "$dir/layers_test.go" rows)
if [ -n "$new" ]; then
  echo "$new"
  echo "::error file=$dir/layers_test.go::layers_test.go: this PR adds or changes the rows above. A package's layer is not changed to get past a rule, and new packages go into internal/{domain,application,infrastructure,app}. Deleting a row is fine."
  fail=1
fi

if [ "$fail" = 0 ]; then echo "archtest: no allowlist entry or layer row added"; fi
exit "$fail"
