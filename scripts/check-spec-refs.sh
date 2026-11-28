#!/bin/sh
# Lists comments and test titles in the source that cite a spec, task or requirement number, which mean
# nothing to a reader and go stale; the reason belongs in plain words instead. Exits 1 if any are found.
#
#   scripts/check-spec-refs.sh          print each match and the count
#   scripts/check-spec-refs.sh --count  print only the count
set -eu
pattern='([Ss]pecs?[ /#]*0[0-9]{2}|\bT0[0-9]{2}\b|\b(FR|SC|NFR)-[0-9]{3}\b|research\.md|tasks\.md|plan\.md|\bR[0-9]+\b ?§|§ ?R[0-9])'
matches=$(git grep -nE "$pattern" -- 'backend/*.go' 'frontend/src/*.ts' 'frontend/src/*.tsx' 'frontend/src/*.css' || true)
count=0
[ -n "$matches" ] && count=$(printf '%s\n' "$matches" | wc -l | tr -d ' ')
if [ "${1:-}" != "--count" ] && [ -n "$matches" ]; then
  printf '%s\n' "$matches"
fi
echo "$count"
[ "$count" -eq 0 ]
