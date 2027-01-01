#!/usr/bin/env bash
set -euo pipefail
umask 077

if [[ $# -lt 1 || ! $1 =~ ^[a-z0-9][a-z0-9.-]*$ ]]; then
  printf 'Usage: bash scripts/test_kubernetes.sh SSD_STORAGE_CLASS [kubectl command ...]\n' >&2
  exit 2
fi
storage_class=$1
shift
kubectl=("${@:-kubectl}")
root=$(cd "$(dirname "$0")/.." && pwd)
namespace="xp-deploy-$(openssl rand -hex 6)"
inputs=$(mktemp -d)
forward_pid=''
created=''

kube() { "${kubectl[@]}" --namespace "$namespace" "$@"; }
cleanup() {
  local status=0
  if [[ -n $forward_pid ]]; then
    kill "$forward_pid" 2>/dev/null || true
    wait "$forward_pid" 2>/dev/null || true
  fi
  if [[ -n $created ]]; then
    "${kubectl[@]}" delete namespace "$namespace" --wait=true --timeout=90s || status=$?
  fi
  rm -rf -- "$inputs"
  return "$status"
}
trap cleanup EXIT
trap 'kube get pods,pvc; kube get events --sort-by=.lastTimestamp | tail -25' ERR

test "$("${kubectl[@]}" get storageclass "$storage_class" -o jsonpath='{.reclaimPolicy}')" = Delete
"${kubectl[@]}" create namespace "$namespace"
created=1
postgres_password=$(openssl rand -hex 32)
runtime_password=$(openssl rand -hex 32)
token=$(openssl rand -hex 32)
printf '%s' "$postgres_password" > "$inputs/postgres-password"
db_tls='sslmode=verify-full&sslrootcert=/xp/database-ca/ca.crt'
printf 'postgresql://xp_dev:%s@postgres:5432/xp?%s' "$postgres_password" "$db_tls" > "$inputs/migrate-url"
printf 'postgresql://xp_runtime:%s@postgres:5432/xp?%s' "$runtime_password" "$db_tls" > "$inputs/runtime-url"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=postgres' \
  -addext 'subjectAltName=DNS:postgres' -keyout "$inputs/db.key" -out "$inputs/db.crt" 2>/dev/null
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=localhost' \
  -addext 'subjectAltName=IP:127.0.0.1' -keyout "$inputs/tls.key" -out "$inputs/tls.crt" 2>/dev/null
printf '[{"token":"%s","actor_id":"kube-operator","write":true,"scope":{"organization_id":"demo","project_id":"deployment","environment_id":"test"}}]\n' \
  "$token" > "$inputs/credentials.json"
printf 'Authorization: Bearer %s\n' "$token" > "$inputs/request.header"
kube create secret generic postgres-config --from-file=password="$inputs/postgres-password" \
  --from-file=tls.key="$inputs/db.key" --from-file=tls.crt="$inputs/db.crt"
kube create secret generic thinkpixelxp-database-ca --from-file=ca.crt="$inputs/db.crt"
kube create secret generic thinkpixelxp-database-migrate --from-file=url="$inputs/migrate-url"
kube create secret generic thinkpixelxp-database-runtime --from-file=url="$inputs/runtime-url"
kube create secret generic thinkpixelxp-control-config --from-file="$inputs/credentials.json" \
  --from-file="$inputs/tls.crt" --from-file="$inputs/tls.key"

kube apply -f - <<YAML
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: thinkpixelxp-artifacts
spec:
  storageClassName: $storage_class
  accessModes: [ReadWriteOnce]
  resources:
    requests:
      storage: 1Gi
---
apiVersion: v1
kind: Service
metadata:
  name: postgres
spec:
  selector:
    app: postgres
  ports:
    - port: 5432
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: postgres
spec:
  serviceName: postgres
  replicas: 1
  selector:
    matchLabels:
      app: postgres
  template:
    metadata:
      labels:
        app: postgres
    spec:
      automountServiceAccountToken: false
      containers:
        - name: postgres
          image: postgres:16.13-alpine
          command: [/bin/sh, -ec]
          args:
            - |
              install -d -m 0700 -o postgres -g postgres /run/xp-pg-tls
              install -m 0600 -o postgres -g postgres /fixture/tls.crt /run/xp-pg-tls/tls.crt
              install -m 0600 -o postgres -g postgres /fixture/tls.key /run/xp-pg-tls/tls.key
              exec docker-entrypoint.sh postgres -c ssl=on -c ssl_cert_file=/run/xp-pg-tls/tls.crt -c ssl_key_file=/run/xp-pg-tls/tls.key
          env:
            - name: PGDATA
              value: /var/lib/postgresql/data/pgdata
            - name: POSTGRES_DB
              value: xp
            - name: POSTGRES_USER
              value: xp_dev
            - name: POSTGRES_PASSWORD_FILE
              value: /fixture/password
          readinessProbe:
            exec:
              command: [pg_isready, -h, 127.0.0.1, -U, xp_dev, -d, xp]
          resources:
            requests:
              cpu: 50m
              memory: 96Mi
            limits:
              memory: 256Mi
          volumeMounts:
            - name: data
              mountPath: /var/lib/postgresql/data
            - name: configuration
              mountPath: /fixture
              readOnly: true
      volumes:
        - name: configuration
          secret:
            secretName: postgres-config
  volumeClaimTemplates:
    - metadata:
        name: data
      spec:
        storageClassName: $storage_class
        accessModes: [ReadWriteOnce]
        resources:
          requests:
            storage: 1Gi
YAML
kube rollout status statefulset/postgres --timeout=180s
kube apply -f "$root/deploy/kubernetes/migrate.yaml"
kube wait --for=condition=complete job/thinkpixelxp-migrate --timeout=120s
kube exec -i postgres-0 -- psql -q -v ON_ERROR_STOP=1 -U xp_dev -d xp <<SQL
CREATE ROLE xp_runtime LOGIN PASSWORD '$runtime_password';
GRANT USAGE ON SCHEMA xp TO xp_runtime;
GRANT SELECT, INSERT ON ALL TABLES IN SCHEMA xp TO xp_runtime;
GRANT UPDATE ON xp.environments, xp.operational_state TO xp_runtime;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA xp TO xp_runtime;
SQL
kube apply -f "$root/deploy/kubernetes/control.yaml"
kube apply -f "$root/deploy/kubernetes/service.yaml"
kube rollout status deployment/thinkpixelxp-control --timeout=180s

open_forward() {
  kube port-forward --address 127.0.0.1 service/thinkpixelxp-control :8443 > "$inputs/forward.log" 2>&1 &
  forward_pid=$!
  for attempt in {1..50}; do
    address=$(awk '/^Forwarding from 127\.0\.0\.1:/ {print $3; exit}' "$inputs/forward.log")
    [[ -n $address ]] && return
    if ! kill -0 "$forward_pid" 2>/dev/null; then
      break
    fi
    sleep 0.1
  done
  cat "$inputs/forward.log" >&2
  return 1
}
open_forward
path=/v1/organizations/demo/projects/deployment/environments/test
base="https://$address$path"
request=(curl -fsS --cacert "$inputs/tls.crt" -H "@$inputs/request.header")
"${request[@]}" -X PUT "$base"
"${request[@]}" -H 'Content-Type: application/json' --data-binary \
  '{"schema_version":"1.0.0","scope":{"organization_id":"demo","project_id":"deployment","environment_id":"test"},"experiment_id":"kube-check","name":"Kubernetes acceptance","created_at":"2026-09-10T00:00:00Z"}' \
  "$base/experiments"
kill "$forward_pid"
wait "$forward_pid" 2>/dev/null || true
forward_pid=''
kube rollout restart deployment/thinkpixelxp-control
kube rollout status deployment/thinkpixelxp-control --timeout=180s
open_forward
base="https://$address$path"
"${request[@]}" "$base/experiments/kube-check" | python3 -c '
import json
import sys
record = json.load(sys.stdin)
assert record["experiment_id"] == "kube-check" and record["name"] == "Kubernetes acceptance"
'
status=$(curl -sS -o /dev/null -w '%{http_code}' --cacert "$inputs/tls.crt" \
  -H "@$inputs/request.header" "${base%/test}/other/experiments/kube-check")
test "$status" = 403
kube get pvc -o custom-columns=NAME:.metadata.name,PHASE:.status.phase,STORAGECLASS:.spec.storageClassName
kube get pods -l app.kubernetes.io/name=thinkpixelxp-control \
  -o custom-columns=NAME:.metadata.name,IMAGE:.spec.containers[0].image,IMAGE_ID:.status.containerStatuses[0].imageID
printf 'Kubernetes migration, scoped registry and restart verified in %s\n' "$namespace"
