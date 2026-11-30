#!/usr/bin/env bash
# End-to-end compatibility test: two fresh servers (containers with systemd and
# their own Docker) get the official Coolify of the given version; the source
# gets real resources; coolify-mirror backs them up, shares them with a share
# code and restores them on the target; then the data and the running state
# are compared. Exit code 0 = compatible, 1 = coolify-mirror failed, 2 = the
# test servers could not be prepared (nothing about compatibility is known).
#
#   lab/e2e.sh COOLIFY_VERSION path/to/coolify-mirror-linux-amd64
#
# E2E_MODE=full moves the whole server instead (backup --full): both panels
# get their own domain first, and the target's panel must still answer on
# its own IP and domain afterwards (the restored database carries the
# source's panel address).
# E2E_MODE=offsite exercises a full backup via rclone/SFTP, retention and a
# systemd schedule, then restores using only the recovery key on a fresh target.
#
# Needs Docker on the host (privileged containers). KEEP=1 keeps the servers.
set -euo pipefail
V="${1:?Coolify version, e.g. 4.3.23}"
MODE="${E2E_MODE:-selective}"
case "$MODE" in selective|full|offsite) ;; *) echo "E2E_MODE must be selective, full or offsite" >&2; exit 2 ;; esac
BIN="$(cd "$(dirname "${2:?coolify-mirror binary}")" && pwd)/$(basename "$2")"
HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="${E2E_REPO:-https://github.com/mtalavi/coolify-mirror}"
BRANCH="${E2E_BRANCH:-main}"
NET=cm-e2e
SRC=cm-e2e-src
DST=cm-e2e-dst
STORE=cm-e2e-store

log() { printf '\n=== %s\n' "$*"; }
on() { local c=$1; shift; docker exec "$c" bash -c "$*"; }
setup_fail() { echo "SETUP FAILED: $*"; exit 2; }

cleanup() {
  [ "${KEEP:-0}" = 1 ] && return
  docker rm -f "$SRC" "$DST" "$STORE" >/dev/null 2>&1 || true
  for c in "$SRC" "$DST"; do docker volume rm "$c-docker" "$c-containerd" "$c-data" >/dev/null 2>&1 || true; done
  docker network rm "$NET" >/dev/null 2>&1 || true
}
# Until coolify-mirror runs, any failure is a failure of the test servers
# (Docker, install, seed): exit 2, so nothing is published about the tool.
PHASE=setup
on_exit() {
  local rc=$?
  cleanup
  if [ "$rc" != 0 ] && [ "$rc" != 2 ] && [ "$PHASE" = setup ]; then
    echo "SETUP FAILED: a preparation step failed (exit $rc)"
    exit 2
  fi
}
trap on_exit EXIT
# E2E_REUSE=1 (with KEEP=1 before): use the servers of the last run as they are.
if [ "${E2E_REUSE:-0}" = 1 ] && docker inspect "$SRC" "$DST" >/dev/null 2>&1; then
  SKIP_INSTALL=1
else
  SKIP_INSTALL=0
  cleanup
fi

if [ "$SKIP_INSTALL" = 0 ]; then
log "build the server image"
docker build -q -t cm-e2e-host "$HERE" >/dev/null
docker network create "$NET" >/dev/null
for c in "$SRC" "$DST"; do
  docker run -d --name "$c" --hostname "$c" --network "$NET" --privileged --cgroupns=private \
    --tmpfs /run --tmpfs /run/lock -v "$c-docker:/var/lib/docker" -v "$c-containerd:/var/lib/containerd" \
    -v "$c-data:/data" cm-e2e-host >/dev/null
done

log "install Coolify $V on both servers"
install() {
  on "$1" 'for i in $(seq 1 60); do systemctl is-system-running >/dev/null 2>&1 && break; [ "$(systemctl is-system-running 2>/dev/null)" = degraded ] && break; sleep 1; done; rm -f /run/nologin'
  cgroup_fix "$1"
  # The installer gives the coolify container 60 s to turn healthy and exits
  # non-zero when a busy host needs longer (4.3.24); /api/health below decides.
  on "$1" "curl -fsSL https://cdn.coollabs.io/coolify/install.sh -o /root/coolify-install.sh && USER=root bash /root/coolify-install.sh $V" >"/tmp/$1-install.log" 2>&1 || echo "installer exited non-zero on $1, waiting for /api/health" >>"/tmp/$1-install.log"
  for i in $(seq 1 120); do
    on "$1" 'curl -fsS http://localhost:8000/api/health' 2>/dev/null | grep -q OK && return 0
    sleep 5
  done
  echo "Coolify did not come up on $1"; tail -40 "/tmp/$1-install.log"; return 1
}
# Docker inside the test servers needs the cpu cgroup controller for
# containers with a CPU weight (Coolify sets one). `docker exec` puts its
# processes into the server's root cgroup; when one is there at the moment
# systemd enables the controllers (right after boot), the kernel refuses
# (EBUSY) and none get enabled. So move whatever sits in the root cgroup into
# init.scope and enable them here; without them the host is unfit.
cgroup_fix() {
  on "$1" 'cd /sys/fs/cgroup && for p in $(cat cgroup.procs); do echo "$p" >init.scope/cgroup.procs 2>/dev/null; done; echo "+cpu +io +memory +pids" >cgroup.subtree_control 2>/dev/null; true'
}
cgroup_ok() {
  cgroup_fix "$1"
  on "$1" 'grep -qw cpu /sys/fs/cgroup/cgroup.subtree_control' || setup_fail "no cpu cgroup controller on $1 (enabled: $(on "$1" 'cat /sys/fs/cgroup/cgroup.subtree_control' 2>&1))"
}
install "$SRC" & p1=$!
install "$DST" & p2=$!
wait $p1 || setup_fail "Coolify $V could not be installed on $SRC"
wait $p2 || setup_fail "Coolify $V could not be installed on $DST"
cgroup_ok "$SRC"
cgroup_ok "$DST"
for c in "$SRC" "$DST"; do
  got=$(on "$c" "docker inspect -f '{{.Config.Image}}' coolify")
  echo "$c: $got"
  case "$got" in *":$V") ;; *) setup_fail "expected Coolify $V" ;; esac
done
fi

log "seed the source"
docker cp "$HERE/bootstrap.php" "$SRC:/root/bootstrap.php"
docker cp "$HERE/e2e_compose.php" "$SRC:/root/e2e_compose.php"
docker cp "$HERE/e2e_coolify48.php" "$SRC:/root/e2e_coolify48.php"
on "$SRC" 'docker cp /root/bootstrap.php coolify:/tmp/bootstrap.php && docker cp /root/e2e_compose.php coolify:/tmp/e2e_compose.php && docker cp /root/e2e_coolify48.php coolify:/tmp/e2e_coolify48.php'
TOKEN=""
for i in $(seq 1 30); do
  out=$(on "$SRC" 'docker exec -e LAB_PASSWORD=e2e-Pa55-word coolify php /tmp/bootstrap.php' 2>&1 || true)
  TOKEN=$(echo "$out" | sed -n 's/^TOKEN=//p')
  [ -n "$TOKEN" ] && break
  sleep 10
done
[ -n "$TOKEN" ] || { echo "$out" | tail -20; setup_fail "no API token"; }
docker cp "$HERE/e2e_seed.sh" "$SRC:/root/e2e_seed.sh"
seed=$(on "$SRC" "bash /root/e2e_seed.sh '$TOKEN' '$REPO' '$BRANCH'") || setup_fail "the source could not be seeded"
INFLUX="" SVC=""
eval "$(echo "$seed" | grep -E '^(COMPOSE|RAW|PG|MY|WEB|INFLUX|SVC)=')"
echo "compose=$COMPOSE raw=$RAW pg=$PG mariadb=$MY web=$WEB${INFLUX:+ influxdb=$INFLUX}${SVC:+ service=$SVC}"

log "wait until everything runs on the source"
# The compose test app refuses to start without data in its volume.
CMARK="compose-$(date +%s)-$RANDOM"
for i in $(seq 1 180); do
  on "$SRC" "docker exec \$(docker ps -q --filter name=^worker-$COMPOSE) sh -c 'echo $CMARK > /data/marker.txt'" 2>/dev/null && break
  sleep 5
done
for i in $(seq 1 180); do
  up=$(on "$SRC" "docker ps --format '{{.Names}} {{.Status}}'" || true)
  if echo "$up" | grep -q "^web-$COMPOSE.*healthy" && echo "$up" | grep -q "^$PG .*healthy" && echo "$up" | grep -q "^$WEB" &&
    echo "$up" | grep -qE "^($RAW-web-1|web-$RAW)[^ ]* .*healthy" &&
    { [ -z "$INFLUX" ] || echo "$up" | grep -q "^$INFLUX .*(healthy)"; } &&
    { [ -z "$SVC" ] || echo "$up" | grep -q "^sleeper-$SVC .*Up"; }; then break; fi
  [ "$i" = 180 ] && { echo "$up"; docker exec -i "$SRC" bash -s <"$HERE/e2e_diag.sh" 2>&1 | sed 's/^/diag| /' || true; setup_fail "source resources did not start"; }
  sleep 5
done
got=$(on "$SRC" "curl -fsS --resolve raw-old.e2e.test:80:127.0.0.1 http://raw-old.e2e.test/" || true)
echo "$got" | grep -q 'app_url=http://raw-old.e2e.test' || setup_fail "the raw compose app does not answer on the source: '$got'"
got=$(on "$SRC" "curl -fsS --resolve shop.raw-old.e2e.test:80:127.0.0.1 http://shop.raw-old.e2e.test/" || true)
echo "$got" | grep -q 'app=lab-raw' || setup_fail "the raw compose app does not answer on a subdomain on the source: '$got'"
# From now on a build of the raw app fails, the way a build that needs the
# source server (or a registry it cannot reach) fails on the target: the
# restore must start it from the restored images, never through a build.
cat >/tmp/cm-e2e-rawbuild.json <<'EOF'
{"docker_compose_custom_build_command":"sh -c 'echo RuntimeError: lab build only works on the source >&2; exit 1'"}
EOF
docker cp /tmp/cm-e2e-rawbuild.json "$SRC:/root/rawbuild.json"
rm -f /tmp/cm-e2e-rawbuild.json
on "$SRC" "curl -fsS -X PATCH http://localhost:8000/api/v1/applications/$RAW -H 'Authorization: Bearer $TOKEN' -H 'Content-Type: application/json' -H 'Accept: application/json' -d @/root/rawbuild.json" >/dev/null ||
  setup_fail "the build command of the raw compose app could not be changed"
MARK="e2e-$(date +%s)-$RANDOM"
on "$SRC" "docker exec \$(docker ps -q --filter name=^$WEB) sh -c 'echo $MARK > /usr/share/nginx/html/marker.txt'"
on "$SRC" "docker exec $PG psql -U e2e -d e2e -v ON_ERROR_STOP=1 -c 'create table t(x int); insert into t select generate_series(1,1234)'" >/dev/null
for c in "$SRC" "$DST"; do docker cp "$HERE/e2e_mariadb.sh" "$c:/root/e2e_mariadb.sh"; done
on "$SRC" "bash /root/e2e_mariadb.sh $MY seed" || setup_fail "the source MariaDB could not be seeded"
# Coolify 4.8+: InfluxDB points, and a file in the existing (external) volume.
EMARK=""
if [ -n "$INFLUX" ]; then
  for c in "$SRC" "$DST"; do docker cp "$HERE/e2e_influx.sh" "$c:/root/e2e_influx.sh"; done
  on "$SRC" "bash /root/e2e_influx.sh $INFLUX seed" || setup_fail "the source InfluxDB could not be seeded"
  EMARK="external-$(date +%s)-$RANDOM"
  on "$SRC" "docker exec \$(docker ps -q --filter name=^$WEB) sh -c 'echo $EMARK > /ext/ext.txt'" || setup_fail "the existing volume is not mounted in the web app"
fi

# Compare contents, not just the number of rows (equal counts can hide damage).
data_digest() {
  on "$1" "docker exec $PG psql -U e2e -d e2e -At -c \"select md5(string_agg(x::text, ',' order by x)) from t\""
}
PG_DIGEST=$(data_digest "$SRC")
[ -n "$PG_DIGEST" ] || setup_fail "no source database checksum"
for c in "$SRC" "$DST"; do
  docker cp "$HERE/e2e_metadata.php" "$c:/root/e2e_metadata.php"
  docker cp "$HERE/e2e_coolify48.php" "$c:/root/e2e_coolify48.php"
  on "$c" 'docker cp /root/e2e_metadata.php coolify:/tmp/e2e_metadata.php'
done
on "$SRC" "docker exec -e ACTION=seed -e APP_UUID=$COMPOSE -e WEB_UUID=$WEB -e LAB_COOLIFY_VERSION=$V coolify php /tmp/e2e_metadata.php"

# Full mode: give each panel its own domain, the way a real server has it,
# and check that the proxy serves it before the move.
panel() { # server host [scheme]
  local sch="${3:-http}"
  on "$1" "docker exec coolify php artisan tinker --execute='\$s = \\App\\Models\\InstanceSettings::get(); \$s->fqdn = \"$sch://$2\"; \$s->save(); \\App\\Models\\Server::find(0)->setupDynamicProxyConfiguration();'" >/dev/null
  for i in $(seq 1 30); do
    on "$1" "curl -fsSk --resolve $2:80:127.0.0.1 --resolve $2:443:127.0.0.1 $sch://$2/api/health" 2>/dev/null | grep -q OK && return 0
    sleep 3
  done
  return 1
}
if [ "$MODE" != selective ]; then
  log "give both panels their own domain"
  panel "$SRC" panel-src.e2e.test || setup_fail "the source panel does not answer on panel-src.e2e.test"
  # https on the target: its route is checked without a trusted certificate
  panel "$DST" panel-dst.e2e.test https || setup_fail "the target panel does not answer on panel-dst.e2e.test"
  DST_IP=$(on "$DST" "docker exec coolify-db psql -U coolify -d coolify -Atc 'select public_ipv4 from instance_settings'")
  echo "source panel http://panel-src.e2e.test, target panel https://panel-dst.e2e.test (target IP $DST_IP)"
fi

PHASE=tool
log "back up and share on the source"
docker cp "$BIN" "$SRC:/usr/local/bin/coolify-mirror"
docker cp "$BIN" "$DST:/usr/local/bin/coolify-mirror"
if [ "$MODE" != offsite ]; then
WHAT="--all"
[ "$MODE" = full ] && WHAT="--full"
on "$SRC" "COOLIFY_MIRROR_COMPAT_URL=off nohup coolify-mirror backup $WHAT --serve --mode direct --host $SRC >/root/share.out 2>&1 &"
for i in $(seq 1 120); do
  CODE=$(on "$SRC" "sed -n 's/^  Share code: \([^ ]*\).*/\1/p' /root/share.out" || true)
  [ -n "$CODE" ] && break
  on "$SRC" 'grep -q ERROR /root/share.out' && { on "$SRC" 'cat /root/share.out'; exit 1; }
  sleep 3
done
[ -n "$CODE" ] || { on "$SRC" 'cat /root/share.out'; echo "no share code"; exit 1; }
on "$SRC" 'grep -E "^  ! " /root/share.out' || true
echo "share code ready (secret omitted)"

# Every backup carries Coolify's own Server Transfer bundle; losing it means
# Coolify changed its exporter (as 4.5.0 did) and the tool must follow.
if on "$SRC" "grep -q 'transfer export failed' /root/share.out"; then
  on "$SRC" "grep 'transfer export failed' /root/share.out" || true
  echo "BAD: the backup has no Coolify transfer bundle"; exit 1
fi
# E2E_SHARE_ONLY=1 (with KEEP=1): stop here, for trying the restore by hand.
if [ "${E2E_SHARE_ONLY:-0}" = 1 ]; then
  echo "SHARE_CODE=$CODE"
  exit 0
fi
else
  # Off-site: a third server holds the backups (SFTP, through rclone). The
  # source makes a recovery key, uploads two backups (one kept there, none
  # here), refuses an unknown destination and runs a scheduled backup; the
  # target restores the newest one with nothing but the recovery key.
  log "off-site: a storage server reached over SFTP with rclone"
  docker rm -f "$STORE" >/dev/null 2>&1 || true
  docker run -d --name "$STORE" --hostname "$STORE" --network "$NET" --privileged --cgroupns=private \
    --tmpfs /run --tmpfs /run/lock cm-e2e-host >/dev/null
  for i in $(seq 1 60); do on "$STORE" 'systemctl is-active ssh' 2>/dev/null | grep -qx active && break; sleep 1; done
  on "$SRC" 'mkdir -p /root/.ssh && rm -f /root/.ssh/store /root/.ssh/store.pub && ssh-keygen -q -t ed25519 -N "" -f /root/.ssh/store'
  PUB=$(on "$SRC" 'cat /root/.ssh/store.pub')
  on "$STORE" "mkdir -p /root/.ssh && chmod 700 /root/.ssh && echo '$PUB' >> /root/.ssh/authorized_keys && chmod 600 /root/.ssh/authorized_keys"
  docker cp "$SRC:/root/.ssh/store" /tmp/cm-e2e-store-key
  on "$DST" 'mkdir -p /root/.ssh && chmod 700 /root/.ssh'
  docker cp /tmp/cm-e2e-store-key "$DST:/root/.ssh/store"
  rm -f /tmp/cm-e2e-store-key
  for c in "$SRC" "$DST"; do
    on "$c" "chmod 600 /root/.ssh/store && rclone config create store sftp host $STORE user root key_file /root/.ssh/store >/dev/null"
  done
  on "$SRC" 'rclone mkdir store:backups'

  log "recovery key, then two uploaded backups (keep 1 there, none here)"
  KEY=$(on "$SRC" 'coolify-mirror recovery-key create' | grep -o 'AGE-SECRET-KEY-1[0-9A-Z]*' | head -1)
  [ -n "$KEY" ] || { echo "BAD: no recovery key"; exit 1; }
  echo "recovery key created (public half kept on the source)"
  for n in 1 2; do
    on "$SRC" "COOLIFY_MIRROR_COMPAT_URL=off coolify-mirror backup --full --to store:backups --keep-remote 1 --keep-local 0" >/tmp/cm-e2e-off.log 2>&1 \
      || { tail -30 /tmp/cm-e2e-off.log; echo "BAD: off-site backup $n failed"; exit 1; }
    grep -E '^(Backup ready|Uploaded|Older|Removed)' /tmp/cm-e2e-off.log || true
  done
  got=$(on "$STORE" 'ls /root/backups')
  [ "$(echo "$got" | grep -c '\.cmb$')" = 1 ] && echo "ok  one backup kept at the destination: $got" || { echo "BAD destination holds: $got"; exit 1; }
  # The name writes a pre-release such as 4.8.0-rc.1 as 4.8.0.rc.1: "-" separates its parts.
  echo "$got" | grep -qF "coolify${V//-/.}-" && echo "ok  the file name carries Coolify $V" || { echo "BAD name without the Coolify version: $got"; exit 1; }
  left=$(on "$SRC" 'ls /data/coolify-mirror/backups/ | grep -c "\.cmb$" || true')
  [ "$left" = 0 ] && echo "ok  nothing left on the source after the checked upload" || { echo "BAD $left backup(s) left on the source"; exit 1; }

  log "an unknown destination is refused before anything is backed up"
  set +e
  out=$(on "$SRC" 'COOLIFY_MIRROR_COMPAT_URL=off coolify-mirror backup --full --to nosuch:x' 2>&1)
  rc=$?
  set -e
  if [ "$rc" != 0 ] && echo "$out" | grep -q 'rclone has no remote'; then echo "ok  unknown destination refused"; else echo "$out" | tail -5; echo "BAD: unknown destination (exit $rc)"; exit 1; fi

  log "scheduled backup (systemd timer), run now"
  on "$SRC" 'coolify-mirror schedule add --name e2e --at 04:00 --full --to store:backups --keep-remote 1'
  on "$SRC" 'coolify-mirror schedule run e2e'
  st=""
  for i in $(seq 1 120); do
    st=$(on "$SRC" 'cat /data/coolify-mirror/schedules/e2e.json 2>/dev/null' || true)
    echo "$st" | grep -q '"ok": true' && break
    echo "$st" | grep -q '"ok": false' && break
    sleep 5
  done
  if echo "$st" | grep -q '"ok": true'; then echo "ok  scheduled backup ran, uploaded and checked"; else
    echo "$st"; on "$SRC" 'journalctl -u coolify-mirror-e2e --no-pager | tail -25' || true
    echo "BAD: the scheduled backup did not finish"; exit 1
  fi
  on "$SRC" 'coolify-mirror schedule list'
  CODE="store:backups"
  RESTORE_EXTRA="--recovery-key $KEY"
fi
log "restore on the target"
cgroup_ok "$DST"
# Selective: the raw compose app moves to a new domain. Its domain is in its
# own Traefik labels and in an env file on the server, not only in Coolify.
RAW_HOST=raw-old.e2e.test
if [ "$MODE" = selective ]; then
  RAW_HOST=raw-new.e2e.test
  RESTORE_EXTRA="${RESTORE_EXTRA:-} --set-domain raw-old.e2e.test=$RAW_HOST"
fi
set +e
on "$DST" "COOLIFY_MIRROR_COMPAT_URL=off coolify-mirror restore $CODE --yes ${RESTORE_EXTRA:-}" | tee /tmp/cm-e2e-restore.log
rc=${PIPESTATUS[0]}
set -e
if [ "$rc" != 0 ]; then
  docker exec -i "$DST" bash -s <"$HERE/e2e_diag.sh" 2>&1 | sed 's/^/diag| /' | tee /tmp/cm-e2e-diag.log || true
  # Docker on the test server could not create a container cgroup: a host
  # problem, not a result about coolify-mirror or this Coolify version.
  grep -q 'error setting cgroup config' /tmp/cm-e2e-diag.log && setup_fail "Docker on $DST could not set up container cgroups (see diag)"
  # The registry or the network of the test host failed while Coolify pulled an image.
  grep -qE 'TLS handshake timeout|failed to fetch anonymous token|i/o timeout|toomanyrequests' /tmp/cm-e2e-diag.log && setup_fail "an image pull on $DST failed on the network or the registry (see diag)"
  echo "restore failed (exit $rc)"; exit 1
fi
grep -q '^SUCCESS' /tmp/cm-e2e-restore.log || { echo "no SUCCESS"; exit 1; }
grep -q 'started from the restored images' /tmp/cm-e2e-restore.log || { echo "the compose app was not started from the restored images"; exit 1; }

log "compare data on the target"
fail=0
got=$(on "$DST" "curl -fsS --resolve nginx.e2e.test:80:127.0.0.1 http://nginx.e2e.test/marker.txt" || true)
[ "$got" = "$MARK" ] && echo "ok  volume file through the proxy" || { echo "BAD volume file: '$got' != '$MARK'"; fail=1; }
got=$(on "$DST" "docker exec $PG psql -U e2e -d e2e -At -c 'select count(*) from t'" || true)
[ "$got" = 1234 ] && echo "ok  database rows" || { echo "BAD database rows: $got"; fail=1; }
on "$DST" "bash /root/e2e_mariadb.sh $MY verify" && echo "ok  MariaDB rows and an account added after the first start" || { echo "BAD MariaDB account or rows"; fail=1; }
got=$(data_digest "$DST" || true)
[ "$got" = "$PG_DIGEST" ] && echo "ok  database contents checksum" || { echo "BAD database contents checksum"; fail=1; }

# A full restore may recreate the Coolify container, so copy the verifier again.
on "$DST" 'docker cp /root/e2e_metadata.php coolify:/tmp/e2e_metadata.php && docker cp /root/e2e_coolify48.php coolify:/tmp/e2e_coolify48.php'
on "$DST" "docker exec -e ACTION=verify -e APP_UUID=$COMPOSE -e WEB_UUID=$WEB -e MODE=$MODE -e LAB_COOLIFY_VERSION=$V coolify php /tmp/e2e_metadata.php" || fail=1
if [ -n "$INFLUX" ]; then
  on "$DST" "bash /root/e2e_influx.sh $INFLUX verify" && echo "ok  InfluxDB points, read with the restored admin token" || { echo "BAD InfluxDB data or token"; fail=1; }
  got=$(on "$DST" "docker exec \$(docker ps -q --filter name=^$WEB) cat /ext/ext.txt" || true)
  [ "$got" = "$EMARK" ] && echo "ok  file in the existing (external) volume" || { echo "BAD existing volume file: '$got' != '$EMARK'"; fail=1; }
  got=$(on "$DST" "docker volume ls -q | grep e2e-external" || true)
  [ "$got" = e2e-external ] && echo "ok  the existing volume kept its exact name" || { echo "BAD existing volume names on the target: '$got'"; fail=1; }
fi
if [ -n "$SVC" ]; then
  on "$DST" "docker exec -e ACTION=verify -e SVC_UUID=$SVC -e WEB_UUID=$WEB coolify php /tmp/e2e_coolify48.php" || fail=1
fi
got=$(on "$DST" "docker exec \$(docker ps -q --filter name=^web-$COMPOSE) printenv SECRET_TOKEN" || true)
[ "$got" = e2e-secret-token-42 ] && echo "ok  compose app secret" || { echo "BAD compose secret: $got"; fail=1; }
got=$(on "$DST" "curl -fsS --resolve web.e2e.test:80:127.0.0.1 http://web.e2e.test/" || true)
echo "$got" | grep -q "marker=$CMARK" && echo "ok  compose app volume data through the proxy" || { echo "BAD compose app: '$got'"; fail=1; }
got=$(on "$DST" "docker exec coolify-db psql -U coolify -d coolify -Atc \"select q.logs from application_deployment_queues q join applications a on a.id::text = q.application_id::text where a.uuid = '$RAW' order by q.id desc limit 1\"" || true)
echo "$got" | grep -q 'Started by coolify-mirror from the restored images' && echo "ok  raw compose app started from the restored images (its build would fail here)" ||
  { echo "BAD raw compose app was not started from the restored images: $(echo "$got" | tail -c 400)"; fail=1; }
got=$(on "$DST" "curl -fsS --resolve $RAW_HOST:80:127.0.0.1 http://$RAW_HOST/" || true)
if echo "$got" | grep -qx "app_url=http://$RAW_HOST" && echo "$got" | grep -qx "cookie_domain=.$RAW_HOST"; then
  echo "ok  raw compose app answers on $RAW_HOST with its env file from the server"
else echo "BAD raw compose app on $RAW_HOST: '$got'"; fail=1; fi
if [ "$MODE" = selective ]; then
  left=$(on "$DST" "grep -rl raw-old /data/coolify/applications/$RAW/ 2>/dev/null; docker exec coolify-db psql -U coolify -d coolify -Atc \"select 'docker_compose_raw' from applications where uuid = '$RAW' and docker_compose_raw like '%raw-old%'\"" || true)
  [ -z "$left" ] && echo "ok  raw compose labels and env file moved to the new domain" || { echo "BAD old domain left in: $left"; fail=1; }
  # The HostRegexp rule for every subdomain moved with the domain, and the
  # restore said in its DNS warning that *.raw-new.e2e.test needs DNS.
  got=$(on "$DST" "curl -fsS --resolve shop.$RAW_HOST:80:127.0.0.1 http://shop.$RAW_HOST/" || true)
  echo "$got" | grep -q 'app=lab-raw' && echo "ok  raw compose app answers on a subdomain (shop.$RAW_HOST): its HostRegexp rule moved" ||
    { echo "BAD raw compose app on shop.$RAW_HOST: '$got'"; fail=1; }
  if grep -q 'subdomains moved' /tmp/cm-e2e-restore.log && grep -q "A  \*\.$RAW_HOST" /tmp/cm-e2e-restore.log; then
    echo "ok  the restore warned that *.$RAW_HOST needs a DNS record"
  else echo "BAD no DNS warning for *.$RAW_HOST in the restore output"; fail=1; fi
elif grep -q 'subdomains moved' /tmp/cm-e2e-restore.log; then
  echo "BAD DNS warning although no domain was changed"; fail=1
fi
if [ "$MODE" != selective ]; then
  got=$(on "$DST" "curl -fsS -m 10 http://127.0.0.1:8000/api/health" || true)
  [ "$got" = OK ] && echo "ok  panel on port 8000" || { echo "BAD panel on port 8000: '$got'"; fail=1; }
  got=$(on "$DST" "curl -fsSk -m 10 --resolve panel-dst.e2e.test:443:127.0.0.1 https://panel-dst.e2e.test/api/health" || true)
  [ "$got" = OK ] && echo "ok  panel on its own domain through the proxy" || { echo "BAD panel on panel-dst.e2e.test: '$got'"; fail=1; }
  got=$(on "$DST" "docker exec coolify-db psql -U coolify -d coolify -Atc \"select coalesce(fqdn,'') || ' ' || coalesce(public_ipv4,'') from instance_settings\"" || true)
  [ "$got" = "https://panel-dst.e2e.test $DST_IP" ] && echo "ok  panel address and IP of the target kept" || { echo "BAD panel identity: '$got'"; fail=1; }
fi
[ "$fail" = 0 ] || exit 1
echo
[ "$MODE" = full ] && echo "FULL RESTORE OK"
[ "$MODE" = offsite ] && echo "OFF-SITE BACKUP AND RESTORE OK"
echo "COMPATIBLE: coolify-mirror $("$BIN" version 2>/dev/null | awk '{print $2}') with Coolify $V"
