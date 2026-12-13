#!/usr/bin/env bash
set -euo pipefail

ENV_NAME="smoke-test-$(date +%s)"
API_URL="${FORGE_API_URL:-http://localhost:8085}"

echo "==> Creating smoke test environment: ${ENV_NAME}"
kubectl apply -f - <<EOF
apiVersion: forge.dev/v1alpha1
kind: Environment
metadata:
  name: ${ENV_NAME}
spec:
  repository: Forge
  pullRequest: 0
  owner: smoke
  image:
    repository: nginx
    tag: alpine
    port: 80
  lifecycle:
    priority: normal
  drift:
    policy: warn
EOF

echo "==> Waiting for environment to be visible via API (max 30s)..."
for i in $(seq 1 15); do
    STATE=$(curl -sf "${API_URL}/api/v1/environments/${ENV_NAME}" \
        | python3 -c "import sys,json; d=json.load(sys.stdin); print(d.get('status',{}).get('lifecycleState','unknown'))" \
        2>/dev/null || echo "unknown")
    echo "    [${i}] state=${STATE}"
    if [ "${STATE}" = "PROVISIONING_FAILED" ]; then
        echo "==> PROVISIONING_FAILED — smoke test failed"
        kubectl delete env "${ENV_NAME}" --ignore-not-found
        exit 1
    fi
    if [ "${STATE}" != "unknown" ]; then
        echo "==> Environment visible in API with state: ${STATE}"
        break
    fi
    sleep 2
done

echo "==> Verifying environment appears in list endpoint..."
COUNT=$(curl -sf "${API_URL}/api/v1/environments" \
    | python3 -c "import sys,json; envs=json.load(sys.stdin); print(sum(1 for e in envs if e.get('metadata',{}).get('name')=='${ENV_NAME}'))" \
    2>/dev/null || echo "0")

if [ "${COUNT}" -lt 1 ]; then
    echo "==> Environment not found in list — smoke test failed"
    kubectl delete env "${ENV_NAME}" --ignore-not-found
    exit 1
fi
echo "==> Environment confirmed in list endpoint"

echo "==> Deleting smoke test environment"
curl -sf -X DELETE "${API_URL}/api/v1/environments/${ENV_NAME}" > /dev/null || \
    kubectl delete env "${ENV_NAME}" --ignore-not-found

echo "==> Smoke test passed"
