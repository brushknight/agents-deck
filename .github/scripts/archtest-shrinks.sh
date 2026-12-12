#!/usr/bin/env bash
# The archtest allowlist and the table of where today's packages stand only
# shrink: fail when this branch adds an entry to allowlist.txt, or adds or
# changes a row in layers_test.go, against its merge base. Deleting is fine,
# and so is changing a comment.
#
# Two kinds of added allowlist line pass:
#   - a line whose comment ends with exactly "# removed by <id>", where <id>
#     is a later PR of the 0.8.0 plan, listed in archtest-plan-ids.txt beside
#     this script as the merge base has it (so a PR can't add the id it uses);
#   - a line of a rule kind that is new: not in closed_kinds below. A PR that
#     adds a rule lists what breaks it today, then adds its kind to
#     closed_kinds, so the kind never opens again, even once its last line
#     is gone.
#     (F01 empties the allowlist; then no such line is left.)
# Usage: archtest-shrinks.sh <base ref>
set -euo pipefail

base=$(git merge-base "$1" HEAD)
dir=backend/internal/archtest
ids_file=.github/scripts/archtest-plan-ids.txt
fail=0

# The rule kinds that have had their first list: a new line of one of these
# needs a label.
closed_kinds="clock rename system import"

# key: an allowlist line without its comment or extra spaces.
key() { sed 's/#.*//' | tr -s ' \t' ' ' | sed 's/^ //; s/ $//'; }
# entries: the keys of a file.
entries() { key | grep -v '^$' | sort -u || true; }
# rows: quoted package paths in layers_test.go, without comments or spaces,
# so gofmt lining the table up again after a deletion is not a change.
rows() { sed 's#//.*##' | grep -E '^[[:space:]]*"(internal|cmd)/' | tr -d ' \t' | sort -u || true; }

# kind: the rule a key belongs to.
kind() {
  case "$1" in
  *" calls time.Now") echo clock ;;
  *" calls os.Rename") echo rename ;;
  *" -> os/exec" | *" -> net/http") echo import ;; # banned in domain and application from the start
  *" -> os" | *" -> os/"* | *" -> net" | *" -> net/"* | *" -> syscall" | *" -> syscall/"*) echo system ;;
  *) echo import ;;
  esac
}

added() { # file, filter
  git cat-file -e "$base:$1" 2>/dev/null || return 0 # new file: nothing to compare with
  comm -13 <(git show "$base:$1" | $2) <(git show "HEAD:$1" | $2)
}

file=$dir/allowlist.txt
new=$(added "$file" entries)
if [ -n "$new" ]; then
  # The ids as the merge base has them; the PR's own list only before it exists there.
  if git cat-file -e "$base:$ids_file" 2>/dev/null; then
    ids=$(git show "$base:$ids_file" | sed 's/#.*//' | tr -s ' \t' '\n' | grep -v '^$' || true)
  else
    ids=$(git show "HEAD:$ids_file" | sed 's/#.*//' | tr -s ' \t' '\n' | grep -v '^$' || true)
  fi
  base_kinds=$(git show "$base:$file" | entries | while IFS= read -r k; do kind "$k"; done | sort -u)
  bad=""
  while IFS= read -r k; do
    kd=$(kind "$k")
    if ! grep -qx "$kd" <<<"$base_kinds" && ! grep -qw "$kd" <<<"$closed_kinds"; then
      echo "ok, a new rule's first list: $k"
      continue
    fi
    line=$(git show "HEAD:$file" | while IFS= read -r l; do if [ "$(key <<<"$l")" = "$k" ]; then echo "$l"; fi; done)
    id=$(sed -nE 's/.*# removed by ([A-Z][0-9]{2}[a-z]?)[[:space:]]*$/\1/p' <<<"$line")
    if [ -n "$id" ] && grep -qx "$id" <<<"$ids"; then
      echo "ok, removed by $id: $k"
    else
      bad+="$k"$'\n'
    fi
  done <<<"$new"
  if [ -n "$bad" ]; then
    printf '%s' "$bad"
    echo "::error file=$file::allowlist.txt only shrinks, and this PR adds the entries above. Fix the import instead of listing it (docs/architecture.md), or, when a later PR of the plan removes it, end the line with \"# removed by <id>\" (an id from $(basename "$ids_file"))."
    fail=1
  fi
fi

new=$(added "$dir/layers_test.go" rows)
if [ -n "$new" ]; then
  echo "$new"
  echo "::error file=$dir/layers_test.go::layers_test.go: this PR adds or changes the rows above. A package's layer is not changed to get past a rule, and new packages go into internal/{domain,application,infrastructure,app}. Deleting a row is fine."
  fail=1
fi

if [ "$fail" = 0 ]; then echo "archtest: no allowlist entry or layer row added that isn't allowed"; fi
exit "$fail"
