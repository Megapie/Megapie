#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

version=$(sh build/version.sh)
arch=$(go env GOARCH)
mkdir -p dist
case "${1:-}" in
    mac)
        [[ $(uname) == Darwin ]] || { echo 'mac requires macOS' >&2; exit 1; }
        [[ $arch == arm64 ]] || { echo 'MegaPie releases for macOS require arm64' >&2; exit 1; }
        # Signed with MegaPie's own self-signed certificate (mac-identity.sh),
        # never with one that names a person unless MAC_SIGN_IDENTITY says so.
        identity=${MAC_SIGN_IDENTITY:-} keychain=()
        if [[ -z $identity ]]; then
            dir=${MAC_SIGN_DIR:-$HOME/.config/megapie-signing}
            [[ -f $dir/identity.p12 ]] || { echo "No $dir/identity.p12: restore the copy releases were signed with, or make the first one with build/mac-identity.sh" >&2; exit 1; }
        fi
        make app VERSION="$version"
        for key in CFBundleShortVersionString CFBundleVersion; do
            plutil -replace "$key" -string "${version%%-*}" MegaPie.app/Contents/Info.plist
        done
        if [[ -z $identity ]]; then
            tmp=$(mktemp -d)
            trap 'security delete-keychain "$tmp/sign.keychain-db" 2>/dev/null || true; rm -rf "$tmp"' EXIT
            pass=$(cat "$dir/password")
            security create-keychain -p "$pass" "$tmp/sign.keychain-db"
            security unlock-keychain -p "$pass" "$tmp/sign.keychain-db"
            security import "$dir/identity.p12" -k "$tmp/sign.keychain-db" -P "$pass" -T /usr/bin/codesign >/dev/null
            security set-key-partition-list -S apple-tool:,apple: -s -k "$pass" "$tmp/sign.keychain-db" >/dev/null
            identity=$(/usr/bin/openssl x509 -in "$dir/identity.pem" -noout -fingerprint -sha1 | sed 's/.*=//; s/://g')
            keychain=(--keychain "$tmp/sign.keychain-db")
        fi
        case ${MAC_TIMESTAMP:-none} in
            required) timestamp=--timestamp ;;
            none) timestamp=--timestamp=none ;;
            *) echo 'MAC_TIMESTAMP must be required or none' >&2; exit 1 ;;
        esac
        codesign --force --options runtime "$timestamp" "${keychain[@]+"${keychain[@]}"}" --sign "$identity" \
            --entitlements build/darwin/magpie.entitlements MegaPie.app
        codesign --verify --deep --strict MegaPie.app
        files=("megapie-mac-$arch-$version.zip")
        ditto -c -k --norsrc --noextattr --keepParent MegaPie.app "dist/${files[0]}"
        ;;
    linux)
        make release-linux VERSION="$version"
        files=()
        for arch in amd64 arm64; do
            files+=("megapie-linux-$arch-$version.tar.gz")
            tar --uid 0 --gid 0 --uname root --gname root -czf "dist/${files[${#files[@]}-1]}" -C dist "megapie-linux-$arch"
        done
        ;;
    windows)
        make release-windows VERSION="$version"
        files=(megapie-windows-amd64.exe megapie-windows-arm64.exe)
        ;;
    *) echo 'usage: make desktop-{mac,linux,windows}' >&2; exit 1 ;;
esac
cd dist
if command -v sha256sum >/dev/null; then
    sha256sum "${files[@]}" > "SHA256SUMS-$1-$version"
else
    shasum -a 256 "${files[@]}" > "SHA256SUMS-$1-$version"
fi
cat "SHA256SUMS-$1-$version"
