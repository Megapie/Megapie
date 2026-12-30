#!/usr/bin/env bash
# Makes the self-signed certificate desktop.sh signs the Mac app with, once.
# macOS knows an app by its bundle id and this certificate, so every release
# has to be signed with the same one: another makes each user grant the
# app's permissions again. Keep a copy of the folder it is in. It names
# nobody.
set -euo pipefail
dir=${MAC_SIGN_DIR:-$HOME/.config/megapie-signing}
[[ ! -e $dir/identity.p12 ]] || { echo "$dir/identity.p12 is there already" >&2; exit 1; }
umask 077
mkdir -p "$dir"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
cat > "$tmp/req.cnf" <<'CNF'
[req]
distinguished_name = dn
x509_extensions = ext
prompt = no
[dn]
CN = MegaPie
[ext]
basicConstraints = critical, CA:false
keyUsage = critical, digitalSignature
extendedKeyUsage = critical, codeSigning
CNF
/usr/bin/openssl rand -hex 24 > "$dir/password"
/usr/bin/openssl req -x509 -newkey rsa:3072 -sha256 -nodes -days 7300 \
    -config "$tmp/req.cnf" -keyout "$tmp/key.pem" -out "$dir/identity.pem" 2>/dev/null
/usr/bin/openssl pkcs12 -export -name MegaPie -inkey "$tmp/key.pem" -in "$dir/identity.pem" \
    -passout "file:$dir/password" -out "$tmp/identity.p12"
mv "$tmp/identity.p12" "$dir/identity.p12"
echo "$dir: $(/usr/bin/openssl x509 -in "$dir/identity.pem" -noout -fingerprint -sha1)"
