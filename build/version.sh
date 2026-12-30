#!/bin/sh
set -eu
cd "$(dirname "$0")/.."

desc=$(git describe --tags --long --dirty --match 'v[0-9]*' --abbrev=9 2>/dev/null || true)
if printf '%s\n' "$desc" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+-[0-9]+-g[0-9a-f]+(-dirty)?$'; then
    desc=${desc#*.}
    case $desc in
        *-0-g*-dirty) ;;
        *-0-g*) desc=${desc%-0-g*} ;; # a release
    esac
    printf '1.%s\n' "$desc"
else
    rev=$(git rev-parse --short=9 HEAD)
    printf '1.0.0-0-g%s\n' "$rev"
fi
