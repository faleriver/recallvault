#!/usr/bin/env bash
# RecallVault Idempotent One-Command Installer (2C4G single-node or cluster split)
# Usage:
#   ./deploy/install.sh                  # Default 2C4G single-node stack on :8080
#   ./deploy/install.sh --demo           # Enable zero-login public DEMO_MODE=true sandbox
#   ./deploy/install.sh --cluster        # Launch split go-gateway + 2x go-worker cluster
#   ./deploy/install.sh --cluster --observability  # Enable Jaeger OTLP distributed tracing
#   ./deploy/install.sh --port 9090      # Override exposed HTTP port
#   ./deploy/install.sh --init-only      # Generate/validate 0600 .env idempotently without starting

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
COMPOSE_FILE="${SCRIPT_DIR}/docker-compose.yml"
ENV_FILE="${SCRIPT_DIR}/.env"

DEMO_FLAG="false"
DEMO_EXPLICIT="false"
CLUSTER_MODE="false"
OBSERVABILITY="false"
INIT_ONLY="false"
PORT_OVERRIDE=""

while [[ $# -gt 0 ]]; do
  case "$1" in
    --demo)
      DEMO_FLAG="true"
      DEMO_EXPLICIT="true"
      shift
      ;;
    --cluster)
      CLUSTER_MODE="true"
      COMPOSE_FILE="${SCRIPT_DIR}/docker-compose.cluster.yml"
      shift
      ;;
    --observability)
      OBSERVABILITY="true"
      shift
      ;;
    --port)
      PORT_OVERRIDE="${2:?--port requires a numeric port}"
      shift 2
      ;;
    --env-file)
      ENV_FILE="${2:?--env-file requires a path}"
      shift 2
      ;;
    --init-only|--dry-run)
      INIT_ONLY="true"
      shift
      ;;
    -h|--help)
      sed -n '2,10p' "$0"
      exit 0
      ;;
    *)
      echo "[error] unknown argument: $1" >&2
      exit 1
      ;;
  esac
done

require_docker() {
  if ! command -v docker >/dev/null 2>&1; then
    echo "[error] docker is not installed or not on PATH." >&2
    exit 1
  fi
  if ! docker compose version >/dev/null 2>&1; then
    echo "[error] Docker Compose v2 plugin ('docker compose') is required." >&2
    exit 1
  fi
  if ! docker info >/dev/null 2>&1; then
    echo "[error] Docker daemon is not reachable. Start Docker or check group permissions." >&2
    exit 1
  fi
}

gen_secret() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 32
  else
    LC_ALL=C tr -dc 'a-f0-9' </dev/urandom | head -c 64
  fi
}

env_has_key() {
  local key="$1"
  [[ -f "$ENV_FILE" ]] && grep -Eq "^${key}=" "$ENV_FILE"
}

env_get_val() {
  local key="$1"
  if [[ -f "$ENV_FILE" ]]; then
    grep -E "^${key}=" "$ENV_FILE" | tail -n 1 | cut -d'=' -f2-
  fi
}

ensure_env_file() {
  mkdir -p "$(dirname "$ENV_FILE")"
  # Enforce 0600 from creation so secrets are never world-readable.
  (
    umask 077
    if [[ ! -f "$ENV_FILE" ]]; then
      cat >"$ENV_FILE" <<EOF
# RecallVault deployment environment (auto-generated with chmod 600)
# Re-running deploy/install.sh NEVER overwrites existing secrets.
APP_PORT=${PORT_OVERRIDE:-8080}
DEMO_MODE=${DEMO_FLAG}
DB_PASSWORD=$(gen_secret)
SESSION_SECRET=$(gen_secret)
TICKET_SECRET=$(gen_secret)
INTERNAL_API_SECRET=$(gen_secret)
EOF
      echo "[info] Generated new 0600 secrets file at ${ENV_FILE}"
    else
      chmod 600 "$ENV_FILE"
      local added=0
      for key in DB_PASSWORD SESSION_SECRET TICKET_SECRET INTERNAL_API_SECRET; do
        if ! env_has_key "$key"; then
          echo "${key}=$(gen_secret)" >>"$ENV_FILE"
          added=$((added + 1))
        fi
      done
      if ! env_has_key "APP_PORT"; then
        echo "APP_PORT=${PORT_OVERRIDE:-8080}" >>"$ENV_FILE"
      fi
      if ! env_has_key "DEMO_MODE"; then
        echo "DEMO_MODE=${DEMO_FLAG}" >>"$ENV_FILE"
      fi
      echo "[info] Preserved existing secrets in ${ENV_FILE} (added ${added} missing key(s))"
    fi
    chmod 600 "$ENV_FILE"
  )
}

require_docker
ensure_env_file

APP_PORT="${PORT_OVERRIDE:-$(env_get_val APP_PORT)}"
APP_PORT="${APP_PORT:-8080}"

EFFECTIVE_DEMO="$(env_get_val DEMO_MODE)"
if [[ "$DEMO_EXPLICIT" == "true" ]]; then
  EFFECTIVE_DEMO="true"
fi
EFFECTIVE_DEMO="${EFFECTIVE_DEMO:-false}"

if [[ "$INIT_ONLY" == "true" ]]; then
  echo "[ok] --init-only complete (env=${ENV_FILE}, perm=$(stat -c '%a' "$ENV_FILE" 2>/dev/null || stat -f '%Lp' "$ENV_FILE"), port=${APP_PORT}, demo=${EFFECTIVE_DEMO})"
  exit 0
fi

COMPOSE_ARGS=(-f "$COMPOSE_FILE" --env-file "$ENV_FILE")
EXTRA_ENV=("APP_PORT=${APP_PORT}" "DEMO_MODE=${EFFECTIVE_DEMO}")

if [[ "$OBSERVABILITY" == "true" ]]; then
  if [[ "$CLUSTER_MODE" != "true" ]]; then
    echo "[warn] --observability enables Jaeger in cluster compose; switching to deploy/docker-compose.cluster.yml"
    COMPOSE_FILE="${SCRIPT_DIR}/docker-compose.cluster.yml"
    COMPOSE_ARGS=(-f "$COMPOSE_FILE" --env-file "$ENV_FILE")
  fi
  COMPOSE_ARGS+=(--profile observability)
  EXTRA_ENV+=("OTEL_EXPORTER_OTLP_ENDPOINT=http://jaeger:4318")
fi

echo "[info] Starting RecallVault stack ($(basename "$COMPOSE_FILE"), port=${APP_PORT}, demo=${EFFECTIVE_DEMO})..."
env "${EXTRA_ENV[@]}" docker compose "${COMPOSE_ARGS[@]}" up -d

HEALTH_URL="http://127.0.0.1:${APP_PORT}/direct/v1/health"
echo "[info] Waiting for ${HEALTH_URL} to report HTTP 200..."
READY="false"
for _ in $(seq 1 60); do
  if curl -fsS --max-time 2 "$HEALTH_URL" >/dev/null 2>&1; then
    READY="true"
    break
  fi
  sleep 1
done

if [[ "$READY" != "true" ]]; then
  echo "[error] Timed out waiting for RecallVault health endpoint ${HEALTH_URL}" >&2
  docker compose "${COMPOSE_ARGS[@]}" ps >&2 || true
  exit 1
fi

echo ""
echo "================================================================"
echo " RecallVault is UP and healthy!"
echo " URL:           http://localhost:${APP_PORT}"
if [[ "$EFFECTIVE_DEMO" == "true" ]]; then
  echo " Mode:          DEMO_MODE=true (zero-login bilingual sandbox)"
else
  echo " First-Run:     http://localhost:${APP_PORT}/setup"
fi
if [[ "$OBSERVABILITY" == "true" ]]; then
  echo " Jaeger UI:     http://localhost:${JAEGER_UI_PORT:-16686}"
fi
echo " Secrets (.env): ${ENV_FILE} (mode 0600)"
echo "================================================================"
