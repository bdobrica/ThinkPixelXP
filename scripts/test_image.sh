#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 ]]; then
    echo "usage: bash scripts/test_image.sh IMAGE [PLATFORM ...]" >&2
    exit 2
fi

image=$1
shift
if [[ $# -eq 0 ]]; then
    set -- "linux/$(go env GOHOSTARCH)"
fi

inputs=$(mktemp -d)
trap 'rm -rf -- "$inputs"' EXIT
# The mounted directory holds only these generated synthetic documents.
chmod 0755 "$inputs"
go run ./tools/xp-aa 7 400 user binary | python3 -c '
import json
import sys
from pathlib import Path

bundle = json.load(sys.stdin)
for name in ("plan", "projection"):
    path = Path(sys.argv[1]) / f"{name}.json"
    path.write_text(json.dumps(bundle[name]))
    path.chmod(0o444)
' "$inputs"

for platform in "$@"; do
    test "$(docker image inspect --platform "$platform" --format '{{.Config.User}}' "$image")" = 65532:65532
    run=(docker run --rm --platform "$platform" --network none --read-only)
    result=$("${run[@]}" \
        -e XP_ORGANIZATION_ID=aa-synthetic -e XP_PROJECT_ID=seed-7 \
        -e XP_ENVIRONMENT_ID=qualification \
        --mount "type=bind,source=$inputs,target=/input,readonly" \
        "$image" xp-statistics analyze /input/plan.json /input/projection.json)
    python3 -c '
import json
import sys

result = json.load(sys.stdin)
assert sum(arm["assigned"] for arm in result["arms"]) == 400
assert result["health"]["decision_grade"] is False
assert "evidence_not_closed" in result["health"]["reasons"]
' <<< "$result"
    if output=$("${run[@]}" "$image" xp-statistics aa 7 400 user binary 2>&1) ||
        [[ "$output" != *"usage: xp-statistics analyze PLAN.json PROJECTION.json"* ]]; then
        echo "Unexpected response to the retired fixture command on $platform" >&2
        exit 1
    fi
    echo "Container preview verified on $platform"
done
