#!/usr/bin/env bash
set -euo pipefail

# Runs 3 consecutive clean starts + scripts/reset.sh + scripts/smoke.sh.
# Uses docker compose if available; otherwise builds and runs the 3 real Go microservices locally
# with file-backed persistence (transparently disclosed).

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
GO_BIN="${GO_BIN:-$(command -v go || true)}"

if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
  for i in 1 2 3; do
    echo "=== Docker Compose Run ${i}/3 ==="
    (cd "${ROOT_DIR}" && docker compose down -v >/dev/null 2>&1 || true)
    (cd "${ROOT_DIR}" && docker compose up --build --wait)
    RUN_TAG="${i}/3" bash "${ROOT_DIR}/scripts/reset.sh"
    RUN_TAG="${i}/3" bash "${ROOT_DIR}/scripts/smoke.sh"
  done
  (cd "${ROOT_DIR}" && docker compose down -v >/dev/null 2>&1 || true)
  exit 0
fi

if [ -z "${GO_BIN}" ]; then
  echo "ERROR: neither Docker engine nor Go toolchain is available" >&2
  exit 1
fi

echo "[smoke_3runs] NOTICE: Docker engine not installed in this container; running 3 clean local builds of the 3 Go microservices (booking-service:8081 + waitlist-worker:8082 + class-api:8080) with file-backed persistence."

TMP_DIR="$(mktemp -d)"
cleanup() {
  for p in ${PIDS:-}; do
    kill "${p}" 2>/dev/null || true
  done
  rm -rf "${TMP_DIR}"
}
trap cleanup EXIT

for i in 1 2 3; do
  echo "=== Local Clean Run ${i}/3 ==="
  RUN_BIN="${TMP_DIR}/run_${i}"
  mkdir -p "${RUN_BIN}"
  (cd "${ROOT_DIR}/reference" && "${GO_BIN}" build -o "${RUN_BIN}/booking-service" ./cmd/booking-service)
  (cd "${ROOT_DIR}/reference" && "${GO_BIN}" build -o "${RUN_BIN}/waitlist-worker" ./cmd/waitlist-worker)
  (cd "${ROOT_DIR}/reference" && "${GO_BIN}" build -o "${RUN_BIN}/class-api" ./cmd/class-api)

  DATA_FILE="${TMP_DIR}/state_${i}.json"
  STORAGE_BACKEND=file DATA_FILE="${DATA_FILE}" BOOKING_SERVICE_ADDR=:8081 CANCEL_CUTOFF_MINUTES=120 SEED=19765 ENABLE_TEST_CLOCK=true \
    "${RUN_BIN}/booking-service" >"${TMP_DIR}/booking_${i}.log" 2>&1 &
  PID1=$!
  WAITLIST_WORKER_ADDR=:8082 BOOKING_SERVICE_URL=http://127.0.0.1:8081 WORKER_POLL_MS=300 \
    "${RUN_BIN}/waitlist-worker" >"${TMP_DIR}/worker_${i}.log" 2>&1 &
  PID2=$!
  CLASS_API_ADDR=:8080 BOOKING_SERVICE_URL=http://127.0.0.1:8081 WAITLIST_WORKER_URL=http://127.0.0.1:8082 CANCEL_CUTOFF_MINUTES=120 SEED=19765 \
    "${RUN_BIN}/class-api" >"${TMP_DIR}/class_${i}.log" 2>&1 &
  PID3=$!
  PIDS="${PID1} ${PID2} ${PID3}"

  for _ in $(seq 1 40); do
    if curl -fsS http://127.0.0.1:8080/healthz >/dev/null 2>&1; then
      break
    fi
    sleep 0.15
  done

  bash "${ROOT_DIR}/scripts/reset.sh"
  RUN_TAG="${i}/3" bash "${ROOT_DIR}/scripts/smoke.sh"

  kill "${PID1}" "${PID2}" "${PID3}" 2>/dev/null || true
  wait "${PID1}" "${PID2}" "${PID3}" 2>/dev/null || true
  PIDS=""
done
