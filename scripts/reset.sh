#!/usr/bin/env bash
set -euo pipefail

echo "Stopping services..."
docker compose stop checkout-svc pricing-svc loadgen

echo "Wiping Loki/Tempo/Prometheus data..."
docker compose down -v lgtm
docker compose up -d lgtm

echo "Re-seeding Postgres..."
docker compose exec -T postgres psql -U pricing -c 'TRUNCATE prices'
docker compose exec -T postgres psql -U pricing -f /docker-entrypoint-initdb.d/0001_seed.sql

NEW_INCIDENT_ID=$(uuidgen)
echo "New INCIDENT_ID=${NEW_INCIDENT_ID}"
sed -i.bak "s/^INCIDENT_ID=.*/INCIDENT_ID=${NEW_INCIDENT_ID}/" .env
sed -i.bak "s/^BUGGY_NPLUS1=.*/BUGGY_NPLUS1=false/" .env
sed -i.bak "s/^SERVICE_VERSION=.*/SERVICE_VERSION=1.0.0/" .env

echo "Bringing services back up in BASELINE state..."
docker compose up -d --force-recreate checkout-svc pricing-svc loadgen

echo "✅ Reset. Wait 30 minutes for baseline traffic, then run trigger-incident.sh."
