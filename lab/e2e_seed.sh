#!/usr/bin/env bash
# Runs inside the e2e source server: creates the resources that are migrated.
#   - a Docker Compose app built from git (this repository, lab/compose-app),
#     with a database, a one-shot migration, secrets and a domain;
#   - a raw compose app (lab/raw-app): images named after the commit, an env
#     file kept on the server, its own Traefik labels with the domain;
#   - a standalone Postgres with rows;
#   - a standalone MariaDB with an account added after its first start;
#   - a Docker image app (nginx) with a volume and a domain;
#   - on Coolify 4.8+: an InfluxDB 2 database, an existing (external) volume
#     on the web app and a service with template revisions.
# Prints the uuids as KEY=VALUE lines.
set -euo pipefail
TOKEN="$1"
REPO="${2:-https://github.com/mtalavi/coolify-mirror}"
BRANCH="${3:-main}"
API=http://localhost:8000/api/v1

api() {
  local method=$1 path=$2 body=${3:-}
  if [ -n "$body" ]; then
    curl -fsS -X "$method" "$API$path" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -H 'Accept: application/json' -d "$body"
  else
    curl -fsS -X "$method" "$API$path" -H "Authorization: Bearer $TOKEN" -H 'Accept: application/json'
  fi
}

server=$(api GET /servers | jq -r '.[0].uuid')
api POST "/servers/$server/proxy/restart" >/dev/null || true
project=$(api POST /projects '{"name":"E2E","description":"compatibility test"}' | jq -r .uuid)
env=$(api GET "/projects/$project/environments" | jq -r '.[] | select(.name=="production") | .uuid')
common="\"project_uuid\":\"$project\",\"environment_uuid\":\"$env\",\"server_uuid\":\"$server\",\"environment_name\":\"production\""

compose=$(api POST /applications/public "{$common,\"name\":\"e2e-compose\",\"git_repository\":\"$REPO\",\"git_branch\":\"$BRANCH\",
  \"build_pack\":\"dockercompose\",\"base_directory\":\"/lab/compose-app\",\"docker_compose_location\":\"/docker-compose.yaml\",
  \"ports_exposes\":\"8080\",\"instant_deploy\":false}" | jq -r .uuid)
# The API cannot set compose domains before the compose file is loaded from git.
docker exec -e U="$compose" -e DOMAIN=http://web.e2e.test:8080 coolify php /tmp/e2e_compose.php >/dev/null
# Loading the compose file already created these variables (empty): set them.
api PATCH "/applications/$compose/envs/bulk" '{"data":[{"key":"DB_PASSWORD","value":"E2e-db-Pa55"},{"key":"SECRET_TOKEN","value":"e2e-secret-token-42"}]}' >/dev/null

raw=$(api POST /applications/public "{$common,\"name\":\"e2e-raw\",\"git_repository\":\"$REPO\",\"git_branch\":\"$BRANCH\",
  \"build_pack\":\"dockercompose\",\"base_directory\":\"/lab/raw-app\",\"docker_compose_location\":\"/docker-compose.yaml\",
  \"ports_exposes\":\"8080\",\"instant_deploy\":false}" | jq -r .uuid)
docker exec -e U="$raw" -e RAW=1 -e DOMAIN=http://raw-old.e2e.test coolify php /tmp/e2e_compose.php >/dev/null
# Settings kept on the server next to the compose file, outside git.
mkdir -p "/data/coolify/applications/$raw/runtime"
printf 'APP_URL=http://raw-old.e2e.test\nCOOKIE_DOMAIN=.raw-old.e2e.test\n' >"/data/coolify/applications/$raw/runtime/app.env"
chmod 600 "/data/coolify/applications/$raw/runtime/app.env"

pg=$(api POST /databases/postgresql "{$common,\"name\":\"e2e-db\",\"postgres_user\":\"e2e\",\"postgres_password\":\"E2e-pg-Pa55\",\"postgres_db\":\"e2e\",\"instant_deploy\":true}" | jq -r .uuid)
my=$(api POST /databases/mariadb "{$common,\"name\":\"e2e-mariadb\",\"mariadb_root_password\":\"E2e-root-Pa55\",\"mariadb_user\":\"e2e\",\"mariadb_password\":\"E2e-my-Pa55\",\"mariadb_database\":\"e2e\",\"instant_deploy\":true}" | jq -r .uuid)

web=$(api POST /applications/dockerimage "{$common,\"name\":\"e2e-web\",\"docker_registry_image_name\":\"nginx\",\"docker_registry_image_tag\":\"alpine\",
  \"ports_exposes\":\"80\",\"domains\":\"http://nginx.e2e.test\",\"instant_deploy\":false}" | jq -r .uuid)
api POST "/applications/$web/storages" '{"type":"persistent","name":"e2e-html","mount_path":"/usr/share/nginx/html"}' >/dev/null

# Coolify 4.8+: an InfluxDB 2 database, an existing Docker volume mounted into
# the web app (is_external: the name must stay as it is), and a service whose
# template revisions ("revert") must travel with it.
influx="" svc=""
if [ "$(docker exec coolify-db psql -U coolify -d coolify -Atc "select to_regclass('public.standalone_influxdbs') is not null")" = t ]; then
  influx=$(api POST /databases/influxdb "{$common,\"name\":\"e2e-influx\",\"instant_deploy\":true}" | jq -r .uuid)
  docker volume create e2e-external >/dev/null
  docker exec -e ACTION=volume -e WEB_UUID="$web" coolify php /tmp/e2e_coolify48.php
  raw48=$(printf 'services:\n  sleeper:\n    image: busybox:1.36\n    command: sleep infinity\n' | base64 -w0)
  svc=$(api POST /services "{$common,\"name\":\"e2e-service\",\"docker_compose_raw\":\"$raw48\",\"instant_deploy\":false}" | jq -r .uuid)
  docker exec -e ACTION=seed -e SVC_UUID="$svc" coolify php /tmp/e2e_coolify48.php
fi

api POST "/applications/$compose/start" >/dev/null
api POST "/applications/$web/start" >/dev/null
api POST "/applications/$raw/start" >/dev/null
echo "COMPOSE=$compose"
echo "RAW=$raw"
echo "PG=$pg"
echo "MY=$my"
echo "WEB=$web"
[ -n "$influx" ] && echo "INFLUX=$influx"
[ -n "$svc" ] && echo "SVC=$svc"
true
