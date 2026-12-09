#!/bin/sh
set -eu

# Run fenfa container with volumes mounted
# Env:
#   IMAGE        - image reference (default: fenfa-server:local)
#   NAME         - container name (default: fenfa)
#   PORT         - host port to map to 8000 (default: 8000)
#   BIND         - bind address (default: 127.0.0.1)
#   DATA_DIR     - host path for database directory (default: "$PWD/data")
#   UPLOADS_DIR  - host path for uploads directory (default: "$PWD/uploads")
#   CONFIG_PATH  - host path to config.json (default: "$PWD/config.json")

IMAGE=${IMAGE:-fenfa-server:local}
NAME=${NAME:-fenfa}
PORT=${PORT:-8000}
BIND=${BIND:-127.0.0.1}
DATA_DIR=${DATA_DIR:-"$PWD/data"}
UPLOADS_DIR=${UPLOADS_DIR:-"$PWD/uploads"}
CONFIG_PATH_EXPLICIT=${CONFIG_PATH:-}
CONFIG_PATH=${CONFIG_PATH:-"$PWD/config.json"}

# Mount an existing config or pass credentials through from the environment.
set -- -e FENFA_ADMIN_TOKEN -e FENFA_UPLOAD_TOKEN -e FENFA_PRIMARY_DOMAIN -e FENFA_MCP_ENABLED
if [ -f "$CONFIG_PATH" ]; then
  set -- "$@" -v "$CONFIG_PATH:/app/config.json:ro"
elif [ -n "${CONFIG_PATH_EXPLICIT:-}" ]; then
  echo "Config file not found: $CONFIG_PATH" >&2
  exit 1
else
  : "${FENFA_ADMIN_TOKEN:?set FENFA_ADMIN_TOKEN or provide config.json}"
fi
mkdir -p "$DATA_DIR" "$UPLOADS_DIR"

# Stop and remove existing container if running
docker stop "$NAME" 2>/dev/null || true
docker rm "$NAME" 2>/dev/null || true

exec docker run -d \
  --name "$NAME" \
  --restart=unless-stopped \
  -p "$BIND:$PORT:8000" \
  -v "$DATA_DIR:/data" \
  -v "$UPLOADS_DIR:/app/uploads" \
  "$@" \
  "$IMAGE"
