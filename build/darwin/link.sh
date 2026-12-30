#!/bin/zsh -f
# cmd/go/internal/work/exec.go adds -lobjc for each package with .m files.
set -eu
cc=$(go env CC)
# Split CC into quoted words without evaluating it as a shell command.
cmd=("${(@Q)${(z)cc}}")
objc=
for arg do
    if [[ $arg == -lobjc ]]; then
        [[ -z $objc ]] || continue
        objc=1
    fi
    cmd+=("$arg")
done
exec "${cmd[@]}"
