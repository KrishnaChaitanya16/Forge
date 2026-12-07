#!/usr/bin/env bash
# Import Forge Kibana dashboards and index pattern.
# Usage: KIBANA_URL=http://localhost:5601 bash import-dashboards.sh
set -euo pipefail

KIBANA_URL="${KIBANA_URL:-http://localhost:5601}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

echo "==> Waiting for Kibana at ${KIBANA_URL}..."
until curl -sf "${KIBANA_URL}/api/status" | grep -q '"level":"available"'; do
  echo "   still waiting..."; sleep 5
done
echo "==> Kibana is ready"

echo "==> Importing dashboards..."
curl -sf -X POST "${KIBANA_URL}/api/saved_objects/_import?overwrite=true" \
  -H "kbn-xsrf: true" \
  --form file=@"${SCRIPT_DIR}/forge-logs-dashboard.ndjson"

echo ""
echo "==> Done. Open ${KIBANA_URL}/app/dashboards to see the Forge dashboards."
