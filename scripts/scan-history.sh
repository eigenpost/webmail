#!/bin/sh
# Scans every commit on every branch for mail addresses and hosts that shouldn't be public: any address
# outside the example domains, and each private pattern (one per line) in the given file, which
# stays out of git. Prints what it finds with the commits that hold it; exits 1 if anything was found.
#
#   scripts/scan-history.sh [patterns-file]   (default .dev/history-scan-patterns)
set -eu
patterns=${1:-.dev/history-scan-patterns}
found=0

# Addresses in any patch, apart from the reserved example domains, local test names and git's own noise.
addresses=$(git log -p --all --no-color --no-ext-diff 2>/dev/null |
  grep -oE '[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}' |
  grep -viE '@(example\.(com|org|net)|[a-z0-9.-]+\.example\.(com|org|net)|localhost|[a-z0-9.-]+\.test|users\.noreply\.github\.com)$' |
  sort | uniq -c | sort -rn || true)
if [ -n "$addresses" ]; then
  found=1
  echo "== Addresses outside the example domains (count, address)"
  echo "$addresses"
fi

# Private patterns: name each commit that adds or removes one.
if [ -f "$patterns" ]; then
  while IFS= read -r pattern; do
    [ -n "$pattern" ] || continue
    commits=$(git log --all --format=%h -S"$pattern" 2>/dev/null | tr '\n' ' ')
    if [ -n "$commits" ]; then
      found=1
      echo "== Private pattern #$(grep -nxF "$pattern" "$patterns" | cut -d: -f1) in: $commits"
    fi
  done < "$patterns"
else
  echo "no private patterns file at $patterns; only the address scan ran" >&2
fi

[ "$found" -eq 0 ] && echo "clean"
exit "$found"
