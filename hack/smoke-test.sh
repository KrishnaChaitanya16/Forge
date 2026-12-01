#!/usr/bin/env bash
set -euo pipefail

ENV_NAME="smoke-test-$(date +%s)"
API_URL="${FORGE_API_URL:-http://localhost:8080}"

echo "==> Creating smoke test environment: ${ENV_NAME}"
curl -sf -X POST "${API_URL}/api/v1/environments" \
    -H "Content-Type: application/json" \
    -d "{
        \"name\": \"${ENV_NAME}\",
        \"image\": \"nginx:alpine\",
        \"repoURL\": \"https://github.com/KrishnaChaitanya16/Forge\",
        \"prBranch\": \"smoke-test\",
        \"prNumber\": 0,
        \"baseRef\": \"main\"
    }"

echo "==> Waiting for environment to become ACTIVE (max 60s)..."
for i in $(seq 1 30); do
    STATE=$(curl -sf "${API_URL}/api/v1/environments/${ENV_NAME}" | grep -o '"lifecycleState":"[^"]*"' | cut -d'"' -f4 || echo "unknown")
    echo "    [${i}] state=${STATE}"
    if [ "${STATE}" = "ACTIVE" ]; then
        echo "==> Environment is ACTIVE"
        break
    fi
    if [ "${STATE}" = "PROVISIONING_FAILED" ]; then
        echo "==> PROVISIONING_FAILED — smoke test failed"
        exit 1
    fi
    sleep 2
done

if [ "${STATE}" != "ACTIVE" ]; then
    echo "==> Timed out waiting for ACTIVE state"
    exit 1
fi

echo "==> Deleting smoke test environment"
curl -sf -X DELETE "${API_URL}/api/v1/environments/${ENV_NAME}"

echo "==> Smoke test passed"
