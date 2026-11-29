#!/usr/bin/env bash
# Reproducible live pprof profiling harness for RecallVault go-core under concurrent
# streaming PNG upload + pure-Go JPEG thumbnailing (ThumbnailPool + sync.Pool) load.
#
# Runs an ephemeral go-core (--mode=gateway) container with opt-in PPROF_ADDR bound
# strictly to 127.0.0.1:6060 (NEVER exposed via Caddy), uses Valkey DB 1 and a temporary
# Postgres user cleaned up on exit so the live :8080 stack stays untouched.
#
# Usage:
#   ./benchmarks/pprof/run_pprof.sh

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${SCRIPT_DIR}/../.." && pwd)"
CONTAINER_NAME="rv-pprof-bench"
PG_CONTAINER="${PG_CONTAINER:-deploy-postgres-1}"
REDIS_CONTAINER="${REDIS_CONTAINER:-deploy-redis-1}"
DOCKER_NET="${DOCKER_NET:-deploy_default}"
INTERNAL_SECRET="${INTERNAL_SECRET:-dev-internal-secret-change-me-32b}"
DB_PASSWORD="${DB_PASSWORD:-recall_dev_pass}"
PPROF_PORT="${PPROF_PORT:-6060}"
API_PORT="${API_PORT:-18081}"
BENCH_USER="pprof_bench_$(date +%s)"
export PPROF_TMPDIR
PPROF_TMPDIR="$(mktemp -d /tmp/rv-pprof-XXXXXX)"

cleanup() {
  echo "[cleanup] Stopping ${CONTAINER_NAME} and removing temporary benchmark user ${BENCH_USER}..."
  docker rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true
  docker exec "${PG_CONTAINER}" psql -U recall -d recall -c "DELETE FROM users WHERE username='${BENCH_USER}';" >/dev/null 2>&1 || true
  docker exec "${REDIS_CONTAINER}" valkey-cli -n 1 FLUSHDB >/dev/null 2>&1 || true
  rm -rf "${PPROF_TMPDIR}" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "[1/6] Building deploy-go-core image (with opt-in PPROF_ADDR support)..."
docker compose -f "${REPO_ROOT}/deploy/docker-compose.yml" build go-core >/dev/null

echo "[2/6] Creating isolated temporary benchmark user (${BENCH_USER})..."
BENCH_UID=$(docker exec "${PG_CONTAINER}" psql -U recall -d recall -tAqc \
  "INSERT INTO users (username, password_hash, role, is_demo) VALUES ('${BENCH_USER}', 'bench-no-login', 'admin', false) RETURNING id;" | head -n 1 | tr -d '[:space:]')

echo "[3/6] Starting isolated go-core (--mode=gateway, PPROF_ADDR=0.0.0.0:6060 bound to 127.0.0.1:${PPROF_PORT})..."
docker rm -f "${CONTAINER_NAME}" >/dev/null 2>&1 || true
docker run -d --name "${CONTAINER_NAME}" \
  --network "${DOCKER_NET}" \
  -p "127.0.0.1:${API_PORT}:8081" \
  -p "127.0.0.1:${PPROF_PORT}:6060" \
  -e HTTP_ADDR=:8081 \
  -e PPROF_ADDR=0.0.0.0:6060 \
  -e DATABASE_URL="postgres://recall:${DB_PASSWORD}@postgres:5432/recall?sslmode=disable" \
  -e REDIS_URL="redis://redis:6379/1" \
  -e PYTHON_GRPC_ADDR="py-intel:50051" \
  -e STORAGE_DIR="/data/blobs" \
  -e TICKET_SECRET="dev-ticket-secret-change-me-32bytes" \
  -e INTERNAL_SECRET="${INTERNAL_SECRET}" \
  -e RATE_LIMIT_PER_MIN=10000 \
  -e THUMB_WORKERS=4 \
  deploy-go-core --mode=gateway >/dev/null

for _ in $(seq 1 30); do
  if curl -fsS "http://127.0.0.1:${API_PORT}/direct/v1/health" >/dev/null 2>&1 && \
     curl -fsS "http://127.0.0.1:${PPROF_PORT}/debug/pprof/" >/dev/null 2>&1; then
    break
  fi
  sleep 0.5
done

echo "[4/6] Driving concurrent 1280x720 PNG uploads & capturing live CPU + heap profiles..."
go run "${SCRIPT_DIR}/upload_load.go" \
  -url "http://127.0.0.1:${API_PORT}/direct/v1/ingest/file" \
  -internal-secret "${INTERNAL_SECRET}" \
  -user-id "${BENCH_UID}" \
  -concurrency 10 \
  -duration 22s > "${SCRIPT_DIR}/upload_load_summary.txt" 2>&1 &
LOAD_PID=$!

# Let uploads saturate ThumbnailPool for 3s before sampling 15s CPU profile
sleep 3
go tool pprof -top -nodecount=25 "http://127.0.0.1:${PPROF_PORT}/debug/pprof/profile?seconds=15" \
  > "${SCRIPT_DIR}/cpu_top.txt" 2>&1

# Sample heap alloc_space & inuse_space right at peak tail of upload load
go tool pprof -top -alloc_space -nodecount=25 "http://127.0.0.1:${PPROF_PORT}/debug/pprof/heap" \
  > "${SCRIPT_DIR}/heap_alloc_space_top.txt" 2>&1
go tool pprof -top -inuse_space -nodecount=25 "http://127.0.0.1:${PPROF_PORT}/debug/pprof/heap" \
  > "${SCRIPT_DIR}/heap_inuse_space_top.txt" 2>&1

wait "${LOAD_PID}"
cat "${SCRIPT_DIR}/upload_load_summary.txt"

echo "[5/6] Waiting for load drain + GC, then capturing goroutine & post-drain heap snapshots..."
sleep 3
curl -fsS "http://127.0.0.1:${PPROF_PORT}/debug/pprof/heap?gc=1" >/dev/null
sleep 1
{
  echo "=== Goroutine count & stacks (debug=1) after load drain ==="
  curl -fsS "http://127.0.0.1:${PPROF_PORT}/debug/pprof/goroutine?debug=1"
  echo ""
  echo "=== go tool pprof -top goroutine ==="
  go tool pprof -top -nodecount=20 "http://127.0.0.1:${PPROF_PORT}/debug/pprof/goroutine" 2>&1
} > "${SCRIPT_DIR}/goroutine_drained.txt"

go tool pprof -top -inuse_space -nodecount=20 "http://127.0.0.1:${PPROF_PORT}/debug/pprof/heap?gc=1" \
  > "${SCRIPT_DIR}/heap_post_drain_inuse_top.txt" 2>&1

echo "[6/6] Recording ThumbnailPool microbenchmark & 50-way singleflight proof..."
(
  cd "${REPO_ROOT}/services/go-core"
  echo "=== 50-way Concurrent Hot URL Singleflight Verification ==="
  CGO_ENABLED=1 go test -count=1 -race -v -run TestSingleflightCoalesces50ConcurrentHotURL ./internal/ingest
  echo ""
  echo "=== Pure-Go ThumbnailPool (sync.Pool) Benchmark ==="
  CGO_ENABLED=0 go test -bench=BenchmarkThumbnailPool -benchmem -benchtime=3s ./internal/ingest
) > "${SCRIPT_DIR}/go_microbench.txt" 2>&1

echo "[ok] All pprof & microbenchmark snapshots written to ${SCRIPT_DIR}/"
