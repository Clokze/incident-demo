#!/usr/bin/env bash
set -euo pipefail

# Create a Viewer service account (read-only) named "claude-code-mcp"
SA_RESP=$(curl -fsS -u admin:admin -H 'Content-Type: application/json' \
    -d '{"name":"claude-code-mcp","role":"Viewer"}' \
    http://localhost:3000/api/serviceaccounts)
SA_ID=$(echo "$SA_RESP" | jq -r '.id')

# Create a token. NOTE: token is shown ONLY once.
TOKEN_RESP=$(curl -fsS -u admin:admin -H 'Content-Type: application/json' \
    -d '{"name":"mcp-token"}' \
    "http://localhost:3000/api/serviceaccounts/${SA_ID}/tokens")
TOKEN=$(echo "$TOKEN_RESP" | jq -r '.key')

echo "GRAFANA_TOKEN=${TOKEN}"
echo "Add the line above to your .env (replace existing GRAFANA_TOKEN)."
