#!/usr/bin/env bash
set -euo pipefail
umask 077

# Use a fresh project and generated credentials. Cleanup is limited to this fixture.
inputs=$(mktemp -d)
project="xp-compose-$(openssl rand -hex 6)"
export XP_DEV_CONFIG_DIR="$inputs" XP_DEV_ARTIFACTS="$inputs/artifacts"
export XP_POSTGRES_PORT=0 XP_CONTROL_PORT=0
if [[ $# -eq 1 ]]; then
  export XP_IMAGE=$1
fi
compose=(docker compose --env-file /dev/null --project-name "$project" --profile control)
cleanup() {
  local status=0
  "${compose[@]}" down --volumes >/dev/null || status=$?
  rm -rf -- "$inputs"
  return "$status"
}
trap cleanup EXIT
mkdir -p "$inputs/control" "$inputs/artifacts"
chmod 0755 "$inputs/control" "$inputs/artifacts"
postgres_password=$(openssl rand -hex 32)
runtime_password=$(openssl rand -hex 32)
database_tls='sslmode=verify-full&sslrootcert=/xp/config/db-ca.crt'
printf '%s' "$postgres_password" > "$inputs/postgres-password"
printf 'XP_DATABASE_URL=postgresql://xp_runtime:%s@postgres:5432/xp?%s\n' "$runtime_password" "$database_tls" > "$inputs/runtime.env"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=localhost' \
  -addext 'subjectAltName=IP:127.0.0.1' -keyout "$inputs/control/tls.key" \
  -out "$inputs/control/tls.crt" 2>/dev/null
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=postgres' \
  -addext 'subjectAltName=DNS:postgres' -keyout "$inputs/postgres-tls.key" \
  -out "$inputs/control/db-ca.crt" 2>/dev/null
scopes=(demo/deployment/test other/deployment/test demo/other/test demo/deployment/other)
for index in "${!scopes[@]}"; do
  token=$(openssl rand -hex 32)
  jq -n --arg token "$token" --arg scope "${scopes[$index]}" --arg actor "operator-$index" '
    ($scope | split("/")) as [$org,$project,$env] |
    {token:$token, actor_id:$actor, write:true,
      scope:{organization_id:$org, project_id:$project, environment_id:$env}}' >> "$inputs/principals.json"
  printf 'Authorization: Bearer %s\n' "$token" > "$inputs/request-$index.header"
done
jq -s . "$inputs/principals.json" > "$inputs/control/credentials.json"
# The host temp directory is private. The non-root container can read the mounted files.
chmod 0444 "$inputs/control/"*

"${compose[@]}" config -q
"${compose[@]}" up -d --wait --wait-timeout 60 postgres
XP_DATABASE_URL="postgresql://xp_dev:$postgres_password@postgres:5432/xp?$database_tls" \
  "${compose[@]}" run --rm --no-deps -e XP_DATABASE_URL xp-control xp-control migrate
"${compose[@]}" exec -T postgres psql -q -v ON_ERROR_STOP=1 -U xp_dev -d xp <<SQL
CREATE ROLE xp_runtime LOGIN PASSWORD '$runtime_password';
GRANT USAGE ON SCHEMA xp TO xp_runtime;
GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA xp TO xp_runtime;
GRANT UPDATE ON xp.environments, xp.operational_state TO xp_runtime;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA xp TO xp_runtime;
SQL
"${compose[@]}" up -d xp-control
address=$("${compose[@]}" port xp-control 8443)
origin="https://$address"
scope_url() {
  local org project env
  IFS=/ read -r org project env <<< "$1"
  printf '%s/v1/organizations/%s/projects/%s/environments/%s' "$origin" "$org" "$project" "$env"
}
request=(curl -fsS --cacert "$inputs/control/tls.crt" --retry 20 --retry-connrefused --retry-delay 1)
for index in "${!scopes[@]}"; do
  url=$(scope_url "${scopes[$index]}")
  "${request[@]}" -H "@$inputs/request-$index.header" -X PUT "$url"
  jq --arg name "Compose acceptance $index" --argjson index "$index" '.[$index].scope as $scope |
    {schema_version:"1.0.0",scope:$scope,experiment_id:"compose-check",name:$name,created_at:"2026-09-10T00:00:00Z"}' \
    "$inputs/control/credentials.json" |
    "${request[@]}" -H "@$inputs/request-$index.header" -H 'Content-Type: application/json' --data-binary @- "$url/experiments"
done
"${compose[@]}" restart xp-control
address=$("${compose[@]}" port xp-control 8443)
origin="https://$address"
for index in "${!scopes[@]}"; do
  url=$(scope_url "${scopes[$index]}")/experiments/compose-check
  "${request[@]}" -H "@$inputs/request-$index.header" "$url" |
    jq -e --arg name "Compose acceptance $index" '.experiment_id == "compose-check" and .name == $name' >/dev/null
  if [[ $index != 0 ]]; then
    status=$(curl -sS -o /dev/null -w '%{http_code}' --cacert "$inputs/control/tls.crt" \
      -H "@$inputs/request-0.header" "$url")
    test "$status" = 403
  fi
done
printf 'Compose migration, scoped registry and restart verified\n'
