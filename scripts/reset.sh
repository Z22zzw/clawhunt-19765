#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"

HTTP_CODE=$(curl -sS -o /tmp/reset_resp_19765.json -w "%{http_code}" -X POST "${BASE_URL}/internal/reset" || true)
if [ "${HTTP_CODE}" != "200" ]; then
  echo "ERROR: reset failed at ${BASE_URL}/internal/reset (http=${HTTP_CODE})" >&2
  cat /tmp/reset_resp_19765.json >&2 2>/dev/null || true
  exit 1
fi
echo "RESET:OK $(cat /tmp/reset_resp_19765.json)"
