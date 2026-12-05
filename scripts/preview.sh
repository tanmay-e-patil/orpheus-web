#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

PORT="${DEV_PORT:-8080}"
VITE_PORT="${VITE_PORT:-5173}"
DEV_HMR="${DEV_HMR:-0}"
SKIP_BUILD="${SKIP_BUILD:-0}"
EXTRA_SONGS="${EXTRA_SONGS:-0}"
USE_INFISICAL="${USE_INFISICAL:-auto}"
INFISICAL_ENV="${INFISICAL_ENV:-dev}"

export DATABASE_URL="${DATABASE_URL:-postgres://orpheus:orpheus@127.0.0.1:54329/orpheus?sslmode=disable}"
export AUTH_COOKIE_SECRET="${AUTH_COOKIE_SECRET:-local-dev-preview-cookie-secret-not-for-prod-32b}"
export DOMAIN="${DOMAIN:-localhost}"
export MUSIC_LIBRARY_PATH="${MUSIC_LIBRARY_PATH:-$ROOT_DIR/.local/music}"
export APP_ENV="development"
export PPROF_ENABLED="${PPROF_ENABLED:-true}"
export OUTBOX_DISPATCH_ENABLED="${OUTBOX_DISPATCH_ENABLED:-false}"
export PORT

if [[ "$DEV_HMR" == "1" ]]; then
  export AUTH_RP_ORIGIN="${AUTH_RP_ORIGIN:-http://localhost:${VITE_PORT}}"
else
  export AUTH_RP_ORIGIN="${AUTH_RP_ORIGIN:-http://localhost:${PORT}}"
fi

DEV_EMAIL="${DEV_EMAIL:-dev@orpheus.local}"
DEV_PASSWORD="${DEV_PASSWORD:-orpheus-dev-password}"

echo "==> Starting local PostgreSQL (compose.dev.yaml)..."
docker compose -f compose.dev.yaml up -d --wait postgres

if [[ "$DEV_HMR" != "1" && "$SKIP_BUILD" != "1" ]]; then
  echo "==> Building frontend..."
  bun run --cwd frontend build
fi

echo "==> Migrating and seeding local database..."
go run ./cmd/devseed -email "$DEV_EMAIL" -password "$DEV_PASSWORD" -music-dir "$MUSIC_LIBRARY_PATH" -extra-songs "$EXTRA_SONGS"

PIDS=()
cleanup() {
  for pid in "${PIDS[@]:-}"; do
    kill "$pid" 2>/dev/null || true
  done
  wait 2>/dev/null || true
}
trap cleanup EXIT INT TERM

echo "==> Starting Orpheus Go server on :${PORT}..."
run_go_server() {
  if [[ "$USE_INFISICAL" == "1" ]] && ! command -v infisical >/dev/null 2>&1; then
    echo "ERROR: USE_INFISICAL=1 requested, but 'infisical' CLI is not installed." >&2
    exit 1
  fi
  local infisical_ready=0
  if command -v infisical >/dev/null 2>&1 && [[ -f ".infisical.json" ]]; then
    if [[ -n "${INFISICAL_TOKEN:-}" ]] || infisical user get token </dev/null >/dev/null 2>&1; then
      infisical_ready=1
    fi
  fi
  if [[ "$USE_INFISICAL" == "1" || ( "$USE_INFISICAL" == "auto" && -z "${YOUTUBE_API_KEY:-}" && "$infisical_ready" == "1" ) ]]; then
    echo "==> Loading secrets from Infisical (--env=${INFISICAL_ENV}) while pinning local DB/origin overrides..."
    infisical run --env="$INFISICAL_ENV" -- env \
      DATABASE_URL="$DATABASE_URL" \
      AUTH_COOKIE_SECRET="$AUTH_COOKIE_SECRET" \
      DOMAIN="$DOMAIN" \
      AUTH_RP_ORIGIN="$AUTH_RP_ORIGIN" \
      MUSIC_LIBRARY_PATH="$MUSIC_LIBRARY_PATH" \
      APP_ENV="$APP_ENV" \
      PPROF_ENABLED="$PPROF_ENABLED" \
      OUTBOX_DISPATCH_ENABLED="$OUTBOX_DISPATCH_ENABLED" \
      RABBITMQ_URL="" \
      PORT="$PORT" \
      go run ./cmd/orpheus
  else
    go run ./cmd/orpheus
  fi
}

run_go_server &
PIDS+=($!)

for _ in $(seq 1 60); do
  if curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.5
done

if ! curl -fsS "http://127.0.0.1:${PORT}/healthz" >/dev/null 2>&1; then
  echo "ERROR: Orpheus server failed to become healthy on :${PORT}" >&2
  exit 1
fi

PREVIEW_URL="http://localhost:${PORT}"
if [[ "$DEV_HMR" == "1" ]]; then
  echo "==> Starting Vite dev server on :${VITE_PORT}..."
  API_PROXY_TARGET="http://127.0.0.1:${PORT}" bun run --cwd frontend dev --host --port "$VITE_PORT" --strictPort &
  PIDS+=($!)
  for _ in $(seq 1 40); do
    if curl -fsS "http://127.0.0.1:${VITE_PORT}/" >/dev/null 2>&1; then
      break
    fi
    sleep 0.5
  done
  PREVIEW_URL="http://localhost:${VITE_PORT}"
  PREVIEW_PORT="$VITE_PORT"
else
  PREVIEW_PORT="$PORT"
fi

TAILSCALE_LINE=""
if command -v tailscale >/dev/null 2>&1; then
  TS_DNS="$(tailscale status --self --json 2>/dev/null | python3 -c "import sys,json; print(json.load(sys.stdin).get('Self',{}).get('DNSName','').rstrip('.'))" 2>/dev/null || true)"
  TS_IP="$(tailscale ip -4 2>/dev/null | head -n 1 || true)"
  if [[ -n "$TS_DNS" ]]; then
    TAILSCALE_LINE=" Tailscale   : http://${TS_DNS}:${PREVIEW_PORT}"
  elif [[ -n "$TS_IP" ]]; then
    TAILSCALE_LINE=" Tailscale   : http://${TS_IP}:${PREVIEW_PORT}"
  fi
fi

cat <<EOF

========================================
 Orpheus Local Dev Preview Ready
----------------------------------------
 Preview URL : ${PREVIEW_URL}
${TAILSCALE_LINE:+${TAILSCALE_LINE}
} Email       : ${DEV_EMAIL}
 Password    : ${DEV_PASSWORD}
 Health      : http://127.0.0.1:${PORT}/healthz
 Metrics     : http://127.0.0.1:${PORT}/metrics
 pprof       : http://127.0.0.1:${PORT}/debug/pprof/
========================================
Press Ctrl-C to stop.
EOF

wait
