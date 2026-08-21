#!/bin/sh
set -eu

printf 'MCP health:\n'
curl -fsS http://127.0.0.1:18060/health
printf '\n\nXiaohongshu authentication:\n'
curl -fsS http://127.0.0.1:18060/api/v1/login/status
printf '\n\nBrowser UI: http://127.0.0.1:6080/vnc.html\n'

if curl -fsS http://127.0.0.1:18061/healthz >/dev/null 2>&1; then
  printf 'Secure Tunnel health:\n'
  curl -fsS http://127.0.0.1:18061/healthz
  printf '\nSecure Tunnel readiness:\n'
  curl -fsS http://127.0.0.1:18061/readyz || true
  printf '\nSecure Tunnel UI: http://127.0.0.1:18061/ui\n'
else
  printf 'Secure Tunnel: not running or not configured yet.\n'
fi
