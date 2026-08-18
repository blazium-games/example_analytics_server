#!/bin/sh
set -eu
URL="${ANALYTICS_SMOKE_URL:-http://127.0.0.1:8091}"
wget -qO- "$URL/health" | grep -q ok
wget -qO- --header='Content-Type: application/json' \
  --post-data='{"app_id":"analytics-module-test","build_id":"dev-local","anonymous":true,"event":"smoke_anonymous","timestamp":"2026-08-17T00:00:00Z","properties":{}}' \
  "$URL/v1/events"
wget -qO- --header='Content-Type: application/json' \
  --post-data='{"app_id":"analytics-module-test","build_id":"dev-local","anonymous":false,"device_uid":"test-device","event":"smoke_identified","timestamp":"2026-08-17T00:00:00Z","properties":{}}' \
  "$URL/v1/events"
BODY="$(wget -qO- "$URL/v1/events?app_id=analytics-module-test")"
echo "$BODY" | grep -q analytics-module-test
echo "$BODY" | grep -q smoke_anonymous
echo "$BODY" | grep -q smoke_identified
echo server-smoke ok
