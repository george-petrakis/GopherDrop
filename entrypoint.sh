#!/bin/sh
# Runs the API server in the background and nginx in the foreground as PID 1. When the server
# exits, for any reason, nginx is stopped too, so the container exits and the restart policy and
# `docker ps` show the failure. Without this, a server that refused to start left nginx up,
# serving the UI and answering every /api request with 502.
set -u

(
  /app/server
  status=$?
  echo "gopherdrop: the API server exited with status $status, stopping the container" >&2
  # PID 1 is this shell until the exec below has run, and a freshly exec'd nginx ignores
  # signals until it has installed its handlers, so keep signalling until nginx exits. The
  # container, and this loop with it, ends when it does.
  while :; do
    if [ "$(cat /proc/1/comm 2>/dev/null)" = nginx ]; then
      kill -TERM 1 2>/dev/null
    fi
    sleep 0.5
  done
) &

exec nginx -g 'daemon off;'
