#!/bin/bash
set -euo pipefail

# Keep the named volume writable by the non-root runtime user on first deployment.
docker volume create bookworm-api_bookworm-data >/dev/null
docker run --rm -v bookworm-api_bookworm-data:/data alpine:3.23 chown 65532:65532 /data

docker compose up -d --build
docker image prune -f

sudo cp Caddyfile /etc/caddy/sites/bookworm-api.caddy
sudo caddy validate --config /etc/caddy/Caddyfile
sudo systemctl reload caddy
