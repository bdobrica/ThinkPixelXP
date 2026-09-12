#!/usr/bin/env bash
set -euo pipefail

# No credential values are printed. Keep this directory outside the repository.
# Server copies are readable inside the non-root container; the enclosing host
# directory is 0700. Client originals remain 0600. Never enable shell tracing.
umask 077
credential_dir=$(mktemp -d "${TMPDIR:-/tmp}/thinkpixelxp-storage.XXXXXXXX")
openssl rand -hex 16 > "$credential_dir/access_key"
openssl rand -hex 32 > "$credential_dir/secret_key"
install -m 0444 "$credential_dir/access_key" "$credential_dir/server_access_key"
install -m 0444 "$credential_dir/secret_key" "$credential_dir/server_secret_key"
printf '%s\n' "$credential_dir"
