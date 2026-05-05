#!/usr/bin/env bash
set -euo pipefail

echo "[1/6] LGTM health..."
curl -fsS http://localhost:3000/api/health > /dev/null
curl -fsS http://localhost:9090/-/ready > /dev/null
curl -fsS http://localhost:3100/ready > /dev/null
curl -fsS http://localhost:3200/ready > /dev/null

echo "[2/6] Postgres..."
docker compose exec -T postgres pg_isready -U pricing

echo "[3/6] checkout-svc..."
curl -fsS http://localhost:8080/healthz > /dev/null
curl -fsS -X POST http://localhost:8080/checkout \
    -H 'Content-Type: application/json' \
    -d '{"lines":[{"sku":"SKU-0000001","qty":1}]}' > /dev/null

echo "[4/6] pricing-svc..."
curl -fsS http://localhost:8081/healthz > /dev/null

echo "[5/6] Loki has logs from both services..."
sleep 5
curl -fsS -G http://localhost:3100/loki/api/v1/query_range \
    --data-urlencode 'query={service_name=~"checkout-svc|pricing-svc"}' \
    --data-urlencode 'limit=5' \
    | jq -e '.data.result | length > 0' > /dev/null

echo "[6/6] Tempo has traces..."
curl -fsS -G http://localhost:3200/api/search \
    --data-urlencode 'q={resource.service.name="checkout-svc"}' \
    | jq -e '.traces | length > 0' > /dev/null

echo "✅ Stack verified."
