#!/usr/bin/env bash
set -euo pipefail

echo "Flipping checkout-svc to BUGGY_NPLUS1=true (simulating a bad deploy)..."
sed -i.bak "s/^BUGGY_NPLUS1=.*/BUGGY_NPLUS1=true/" .env
sed -i.bak "s/^SERVICE_VERSION=.*/SERVICE_VERSION=1.1.0-buggy/" .env

docker compose up -d --force-recreate checkout-svc

echo "✅ Incident triggered. Symptom should appear in ~60 seconds."
echo "Smoking gun: { service_name=\"checkout-svc\" } |~ \"pool exhausted\""
