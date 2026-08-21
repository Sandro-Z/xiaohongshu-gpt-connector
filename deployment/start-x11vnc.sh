#!/bin/sh
set -eu

vnc_password_file=/app/data/vnc_password
vnc_auth_file=/app/data/vnc_passwd

umask 077
if [ ! -s "$vnc_password_file" ]; then
  vnc_password_value="$(head -c 18 /dev/urandom | base64 | tr -d '\n')"
  printf '%s\n' "$vnc_password_value" > "$vnc_password_file"
fi

if [ ! -s "$vnc_auth_file" ]; then
  x11vnc -storepasswd "$(sed -n '1p' "$vnc_password_file")" "$vnc_auth_file" >/dev/null
fi

exec x11vnc \
  -display :99 \
  -forever \
  -shared \
  -localhost \
  -rfbport 5900 \
  -rfbauth "$vnc_auth_file" \
  -noxdamage
