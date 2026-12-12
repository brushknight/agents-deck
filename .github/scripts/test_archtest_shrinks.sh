#!/usr/bin/env bash
# Tests for archtest-shrinks.sh on a made-up repository in a temporary folder.
# Usage: test_archtest_shrinks.sh
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cd "$tmp"
git init -q -b main .
git config user.email test@example.com
git config user.name test
mkdir -p backend/internal/archtest .github/scripts
cp "$here/archtest-shrinks.sh" .github/scripts/
printf 'R02 Q02\nF01\n' >.github/scripts/archtest-plan-ids.txt
cat >backend/internal/archtest/allowlist.txt <<'LIST'
# a comment
internal/daemon -> internal/tmux                 # I03
internal/daemon -> os/exec                       # I10
internal/links calls time.Now                    # D04
LIST
printf 'var standing = map[string]layer{\n\t"internal/daemon": application,\n}\n' >backend/internal/archtest/layers_test.go
git add -A && git commit -qm base
git branch base

failed=0
# case <name> <want: pass|fail> <line to add, or "-" to delete the first entry>
case_() {
  git checkout -q -B "case" base
  if [ "$3" = "-" ]; then
    sed -i.bak '2d' backend/internal/archtest/allowlist.txt
  else
    # Not the last line, so the script has to find it among others.
    sed -i.bak "2i\\
$3
" backend/internal/archtest/allowlist.txt
  fi
  rm -f backend/internal/archtest/*.bak
  git commit -qam "$1"
  if .github/scripts/archtest-shrinks.sh base >out.txt 2>&1; then got=pass; else got=fail; fi
  if [ "$got" = "$2" ]; then echo "ok   $1"; else echo "FAIL $1: got $got, want $2"; cat out.txt; failed=1; fi
}

case_ "a removal passes" pass "-"
case_ "an unlabelled line fails" fail "internal/store -> internal/tmux"
case_ "a line labelled with an id not in the plan fails" fail "internal/store -> internal/tmux   # removed by Z99"
case_ "a line labelled with a merged or unknown id fails" fail "internal/store -> internal/tmux   # removed by R01"
case_ "a label that doesn't end the comment fails" fail "internal/store -> internal/tmux   # removed by Q02, maybe"
case_ "a label with a full stop fails" fail "internal/store -> internal/tmux   # removed by Q02."
case_ "a label that says the opposite fails" fail "internal/store -> internal/tmux   # never removed by Q02"
case_ "a label without its # fails" fail "internal/store -> internal/tmux   # see Q02; removed by Q02"
case_ "a line labelled with a later PR passes" pass "internal/store -> internal/tmux   # agents.json # removed by Q02"
case_ "a closed kind with no line at the base still needs a label (os.Rename)" fail "internal/node calls os.Rename"
case_ "a closed kind with no line at the base still needs a label (domain imports os)" fail "internal/links -> os"
case_ "a closed kind, labelled, passes" pass "internal/links -> os   # removed by Q02"
case_ "a line of a kind the base has fails (time.Now)" fail "internal/pets calls time.Now"
case_ "os/exec is not a new kind" fail "internal/store -> os/exec"

# The clock kind's last line is gone at the base: an unlabelled one still fails.
git checkout -q -B noclock base
sed -i.bak '/calls time.Now/d' backend/internal/archtest/allowlist.txt && rm -f backend/internal/archtest/*.bak
git commit -qam "no clock line"
git checkout -q -B "case" noclock
echo "internal/pets calls time.Now" >>backend/internal/archtest/allowlist.txt
git commit -qam clock
if .github/scripts/archtest-shrinks.sh noclock >out.txt 2>&1; then echo "FAIL a kind whose last line is gone opened again"; cat out.txt; failed=1; else echo "ok   a kind whose last line is gone stays closed"; fi

# The PR adds an id to the list and names it: the list is read from the merge base.
git checkout -q -B "case" base
echo "Z99" >>.github/scripts/archtest-plan-ids.txt
echo "internal/store -> internal/tmux   # removed by Z99" >>backend/internal/archtest/allowlist.txt
git commit -qam "own id"
if .github/scripts/archtest-shrinks.sh base >out.txt 2>&1; then echo "FAIL an id the PR added itself passed"; cat out.txt; failed=1; else echo "ok   an id the PR added itself fails"; fi

# A new layer row still fails, labelled or not.
git checkout -q -B "case" base
printf 'var standing = map[string]layer{\n\t"internal/daemon": application,\n\t"internal/filestore": application, // removed by R02\n}\n' >backend/internal/archtest/layers_test.go
git commit -qam row
if .github/scripts/archtest-shrinks.sh base >out.txt 2>&1; then echo "FAIL a new layer row passed"; failed=1; else echo "ok   a new layer row fails"; fi

exit "$failed"
