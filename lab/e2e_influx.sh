#!/usr/bin/env bash
# Runs inside an e2e server (Coolify 4.8+): points written to an InfluxDB 2
# database must arrive whole, readable with the admin token Coolify keeps
# for it (so the restored token and the restored data belong together).
#   e2e_influx.sh CONTAINER seed|verify
set -euo pipefail
C=$1
flux() { docker exec "$C" sh -c 'influx query --raw -t "$DOCKER_INFLUXDB_INIT_ADMIN_TOKEN" -o "$DOCKER_INFLUXDB_INIT_ORG" "$1"' sh "$1"; }
for i in $(seq 1 60); do
  docker exec "$C" influx ping >/dev/null 2>&1 && break
  [ "$i" = 60 ] && { echo "InfluxDB $C is not ready"; docker logs --tail 20 "$C" 2>&1; exit 1; }
  sleep 5
done
# 500 points, v = 1..500: count 500, sum 125250.
Q='from(bucket: "'"$(docker exec "$C" printenv DOCKER_INFLUXDB_INIT_BUCKET)"'") |> range(start: 2023-01-01T00:00:00Z, stop: 2024-01-01T00:00:00Z)
  |> filter(fn: (r) => r._measurement == "e2e") |> group() |> sum()'
case "$2" in
seed)
  docker exec "$C" sh -c 'i=1; while [ $i -le 500 ]; do echo "e2e,src=lab v=${i}i $((1700000000 + i))"; i=$((i + 1)); done >/tmp/e2e.lp
    influx write -t "$DOCKER_INFLUXDB_INIT_ADMIN_TOKEN" -o "$DOCKER_INFLUXDB_INIT_ORG" -b "$DOCKER_INFLUXDB_INIT_BUCKET" --precision s -f /tmp/e2e.lp
    rm -f /tmp/e2e.lp'
  ;&
verify)
  got=$(flux "$Q" 2>&1 || true)
  echo "$got" | tr -d '\r' | grep -qE ',125250$' || { echo "InfluxDB $C sum: $got"; exit 1; }
  ;;
*) echo "seed or verify" >&2; exit 2 ;;
esac
