#!/usr/bin/env bash
set -euo pipefail

BASE_URL="${BASE_URL:-http://127.0.0.1:8080}"
RUN_TAG="${RUN_TAG:-1/1}"

# 1. Health check must return 200 and status=ok (explicit fail on missing dependency)
HEALTH=$(curl -fsS "${BASE_URL}/healthz") || {
  echo "ERROR: /healthz failed at ${BASE_URL}" >&2
  exit 1
}
python3 - "${HEALTH}" <<'PY'
import json, sys
data = json.loads(sys.argv[1])
if data.get("status") != "ok":
    print(f"ERROR: unhealthy service: {data}", file=sys.stderr)
    sys.exit(1)
deps = data.get("dependencies", {})
for k, v in deps.items():
    if v != "ok":
        print(f"ERROR: dependency {k} is {v}", file=sys.stderr)
        sys.exit(1)
PY

# 2. Legacy class schedule & card query
CLASSES=$(curl -fsS "${BASE_URL}/api/v1/classes")
CARDS=$(curl -fsS "${BASE_URL}/api/v1/members/MEM-001/cards")

# 3. Create booking & cancel
BOOK=$(curl -fsS -X POST -H "Content-Type: application/json" \
  -d '{"class_id":"CLS-YOGA-01","member_id":"MEM-001"}' \
  "${BASE_URL}/api/v1/bookings")

BOOK_ID=$(python3 -c 'import json,sys; d=json.loads(sys.argv[1]); assert d["status"]=="CONFIRMED"; print(d["id"])' "${BOOK}")
CANCEL=$(curl -fsS -X POST -H "Content-Type: application/json" \
  -d '{}' "${BASE_URL}/api/v1/bookings/${BOOK_ID}/cancel")

python3 - "${CLASSES}" "${CARDS}" "${CANCEL}" <<'PY'
import json, sys
classes = json.loads(sys.argv[1])["classes"]
assert len(classes) >= 6, f"expected >=6 classes, got {len(classes)}"
cards = json.loads(sys.argv[2])["cards"]
assert len(cards) >= 1 and cards[0]["remaining_credits"] == 10
cancel = json.loads(sys.argv[3])
assert cancel["booking"]["status"] == "CANCELLED"
assert cancel["credit_refunded"] == 1
PY

echo "SMOKE:PASS run=${RUN_TAG}"
