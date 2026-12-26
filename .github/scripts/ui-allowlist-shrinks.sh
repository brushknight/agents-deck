#!/usr/bin/env bash
# The UI allowlists (Flutter architecture, pet art parity, the web
# dashboard's layers) only shrink: fail when this branch adds an entry to
# one, or raises a file's count of colour literals, against its merge base. Deleting a line, lowering a count and
# changing a comment are fine. A list that does not exist at the merge base
# is its first list.
# Usage: ui-allowlist-shrinks.sh <base ref>
set -euo pipefail

base=$(git merge-base "$1" HEAD)
files="clients/flutter/agents_ui/test/architecture_allowlist.txt clients/macos/test/architecture_allowlist.txt
  clients/flutter/agents_ui/test/pet_parity_allowlist.txt
  backend/internal/infrastructure/httpserver/web/layers_allowlist.txt"
fail=0

# entries: the lines of a list without comments or extra spaces.
entries() { sed 's/#.*//' | tr -s ' \t' ' ' | sed 's/^ //; s/ $//' | grep -v '^$' | sort -u || true; }

for file in $files; do
  git cat-file -e "$base:$file" 2>/dev/null || continue
  old=$(git show "$base:$file" | entries)
  new=$(git show "HEAD:$file" | entries)
  bad=""
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    if [[ "$line" =~ ^(.+)\ has\ ([0-9]+)\ Color\(0x$ ]]; then
      path=${BASH_REMATCH[1]} n=${BASH_REMATCH[2]}
      was=$(grep -E "^$(sed 's/[.[\*^$/]/\\&/g' <<<"$path") has [0-9]+ Color\(0x$" <<<"$old" | sed -E 's/.* has ([0-9]+) .*/\1/' || true)
      if [ -n "$was" ] && [ "$n" -le "$was" ]; then continue; fi
    fi
    bad+="$line"$'\n'
  done < <(comm -13 <(echo "$old") <(echo "$new"))
  if [ -n "$bad" ]; then
    printf '%s' "$bad"
    echo "::error file=$file::$(basename "$file") only shrinks, and this PR adds the entries above. Fix the code instead of listing it (docs/frontend.md)."
    fail=1
  fi
done

if [ "$fail" = 0 ]; then echo "ui allowlists: nothing added"; fi
exit "$fail"
