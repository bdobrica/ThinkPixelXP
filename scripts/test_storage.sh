#!/usr/bin/env bash
set -euo pipefail

test_secrets=$(bash scripts/storage_credentials.sh)
test_container=""
cleanup() {
  if [[ "$test_container" =~ ^[a-f0-9]{64}$ ]]; then
    docker stop "$test_container" >/dev/null
  fi
  # Exact synthetic files in this script's freshly-created directory only.
  rm -- "$test_secrets/access_key" "$test_secrets/secret_key" \
    "$test_secrets/server_access_key" "$test_secrets/server_secret_key"
  rmdir -- "$test_secrets"
}
trap cleanup EXIT
test_container=$(docker run --rm -d \
  --tmpfs /data:uid=10001,gid=10001,mode=0700 \
  --tmpfs /logs:uid=10001,gid=10001,mode=0700 \
  -v "$test_secrets/server_access_key:/run/secrets/access_key:ro" \
  -v "$test_secrets/server_secret_key:/run/secrets/secret_key:ro" \
  -e RUSTFS_ACCESS_KEY_FILE=/run/secrets/access_key \
  -e RUSTFS_SECRET_KEY_FILE=/run/secrets/secret_key \
  -e RUSTFS_CONSOLE_ENABLE=false -e RUSTFS_OBS_LOGGER_LEVEL=error \
  -e RUSTFS_OBS_LOG_DIRECTORY=/logs \
  -p 127.0.0.1::9000 rustfs/rustfs:1.0.0-rc.5 /data)
[[ "$test_container" =~ ^[a-f0-9]{64}$ ]]
test_port=$(docker port "$test_container" 9000/tcp)
test_port=${test_port##*:}
[[ "$test_port" =~ ^[0-9]+$ ]]
export XP_S3_ENDPOINT="http://127.0.0.1:$test_port"
export XP_S3_ACCESS_KEY_FILE="$test_secrets/access_key"
export XP_S3_SECRET_KEY_FILE="$test_secrets/secret_key"
export XP_S3_BUCKET=xp-storage-compatibility XP_S3_REGION=us-east-1
export XP_S3_PATH_STYLE=1 XP_S3_ALLOW_LOOPBACK_HTTP=1
unset XP_S3_SESSION_TOKEN_FILE
for attempt in {1..60}; do
  if curl --silent --fail "$XP_S3_ENDPOINT/health/ready" >/dev/null; then break; fi
  sleep 1
done
curl --silent --fail "$XP_S3_ENDPOINT/health/ready" >/dev/null
go run ./cmd/xp-storage create-bucket
if (( $# > 0 )); then
  XP_TEST_S3=1 "$@"
  exit
fi
XP_TEST_S3=1 go test -race -count=1 -v ./objectstore/...
XP_TEST_DATASETS=1 go test -race -count=1 -v ./datasets
