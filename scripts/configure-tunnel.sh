#!/bin/sh
set -eu

project_dir=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
tunnel_data_dir=/data/xiaohongshu-gpt-connector/tunnel

printf 'OpenAI tunnel_id (tunnel_ + 32 lowercase hex): '
IFS= read -r tunnel_id_input
case "$tunnel_id_input" in
  tunnel_[0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]) ;;
  *) printf 'Invalid tunnel_id.\n' >&2; exit 2 ;;
esac

printf 'OpenAI runtime API key (input hidden): '
stty -echo
IFS= read -r tunnel_key_input
stty echo
printf '\n'
if [ -z "$tunnel_key_input" ]; then
  printf 'Runtime API key cannot be empty.\n' >&2
  exit 2
fi

umask 077
printf 'CONTROL_PLANE_TUNNEL_ID=%s\n' "$tunnel_id_input" > "$tunnel_data_dir/runtime.env"
printf '%s' "$tunnel_key_input" > "$tunnel_data_dir/control_plane_api_key"
unset tunnel_key_input

if docker info >/dev/null 2>&1; then
  docker compose -f "$project_dir/docker-compose.yml" --profile tunnel up -d tunnel-client
elif sudo -n docker info >/dev/null 2>&1; then
  sudo -n docker compose -f "$project_dir/docker-compose.yml" --profile tunnel up -d tunnel-client
else
  printf 'Tunnel credentials were stored, but Docker access is unavailable. Start it later with:\n' >&2
  printf '  sudo docker compose -f %s/docker-compose.yml --profile tunnel up -d tunnel-client\n' "$project_dir" >&2
  exit 3
fi

printf 'Secure Tunnel container started. Admin UI: http://127.0.0.1:18061/ui\n'
