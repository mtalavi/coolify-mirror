package engine

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/archive"
	"github.com/mtalavi/coolify-mirror/internal/docker"
	"github.com/mtalavi/coolify-mirror/internal/run"
)

// PostgreSQL, MySQL and MariaDB data is saved with the database's own dump
// tool (pg_dumpall / mysqldump) instead of copying its data directory: the
// dump is transactionally consistent without pausing the database and does
// not depend on the on-disk format. On restore the data volume is created
// empty, the same image initialises it with the same credentials in a
// temporary container, and the dump is loaded before Coolify starts anything.
//
// Every other engine (Redis, MongoDB, ClickHouse, SQLite, InfluxDB 2, ...) is
// copied as files while its containers are frozen (or stopped), which is the
// state a power cut leaves behind. InfluxDB 2 in particular is copied this
// way, not with `influx backup`/`influx restore`: its BoltDB metadata is
// written copy-on-write behind an fsync'd meta page and its time series are
// TSM files plus a write-ahead log replayed at start, so a frozen copy of both
// volumes (data and config) opens cleanly. `influx restore --full` would also
// need a running, already set up server and its operator token on the target;
// the copied volumes instead carry the same users and tokens, among them the
// admin token Coolify keeps and passes as DOCKER_INFLUXDB_INIT_ADMIN_TOKEN,
// so the restored row and the restored data agree.

// Database engines handled with native dumps.
const (
	EnginePostgres = "postgresql"
	EngineMySQL    = "mysql" // MySQL and MariaDB
)

const prefixDumps = "dumps"

// DumpEntry is one database container saved as a native dump.
type DumpEntry struct {
	Owner     string   `json:"owner"`     // resource uuid
	Container string   `json:"container"` // container name on the source
	Engine    string   `json:"engine"`
	Image     string   `json:"image"`
	Volume    string   `json:"volume"`   // data volume (restored empty, then loaded)
	DataDir   string   `json:"data_dir"` // where the volume is mounted
	Env       []string `json:"env"`      // container environment (credentials for init)
	Size      int64    `json:"size"`
}

func (d DumpEntry) entryName() string { return prefixDumps + "/" + d.Container + ".sql" }

type containerInfo struct {
	Name   string
	Image  string
	Env    []string
	Mounts []docker.Mount
}

func inspectContainer(ctx context.Context, id string) (*containerInfo, error) {
	out, err := run.Output(ctx, "docker", "inspect", "--format", "{{json .}}", id)
	if err != nil {
		return nil, err
	}
	var raw struct {
		Name   string
		Config struct {
			Image string
			Env   []string
		}
		Mounts []docker.Mount
	}
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, err
	}
	return &containerInfo{Name: strings.TrimPrefix(raw.Name, "/"), Image: raw.Config.Image, Env: raw.Config.Env, Mounts: raw.Mounts}, nil
}

func envValue(env []string, keys ...string) string {
	for _, k := range keys {
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, k+"="); ok && v != "" {
				return v
			}
		}
	}
	return ""
}

// detectDump decides whether a running container is a PostgreSQL/MySQL/MariaDB
// server whose data volume can be saved as a dump. It only accepts the
// official image layouts (credentials in POSTGRES_*/MYSQL_*/MARIADB_*
// variables, data in a named volume), so a restore can re-create it exactly.
func detectDump(ctx context.Context, id, owner string) (*DumpEntry, string) {
	ci, err := inspectContainer(ctx, id)
	if err != nil {
		return nil, ""
	}
	has := func(bin string) bool {
		_, err := run.Output(ctx, "docker", "exec", id, "sh", "-c", "command -v "+bin)
		return err == nil
	}
	var engine, dataDir string
	switch {
	case envValue(ci.Env, "POSTGRES_USER_FILE") != "":
		return nil, "" // the user is only known inside: its files are copied
	case envValue(ci.Env, "POSTGRES_PASSWORD", "POSTGRES_USER") != "" && has("pg_dumpall"):
		engine = EnginePostgres
		dataDir = envValue(ci.Env, "PGDATA")
		if dataDir == "" {
			dataDir = "/var/lib/postgresql/data"
		}
	case envValue(ci.Env, "MYSQL_ROOT_PASSWORD", "MARIADB_ROOT_PASSWORD") != "" && (has("mysqldump") || has("mariadb-dump")):
		engine, dataDir = EngineMySQL, "/var/lib/mysql"
	default:
		return nil, ""
	}
	for _, m := range ci.Mounts {
		if m.Type != "volume" || m.Name == "" {
			continue
		}
		// The volume holds the data directory (PGDATA may be a sub folder).
		if m.Destination == dataDir || strings.HasPrefix(dataDir, strings.TrimSuffix(m.Destination, "/")+"/") {
			return &DumpEntry{Owner: owner, Container: ci.Name, Engine: engine, Image: ci.Image,
				Volume: m.Name, DataDir: m.Destination, Env: ci.Env}, ""
		}
	}
	return nil, fmt.Sprintf("%s (%s) keeps its data outside a named volume; its files are copied instead of a %s dump", ci.Name, engine, engine)
}

// Every client this tool runs inside a database container talks to the
// server of that container, over its local socket. Stacks that give the
// database the same environment block as the app set the client's host
// variables there too: Plane puts PGHOST=plane-db on its PostgreSQL, so
// pg_dumpall went over TCP to the service name, where the server asks for a
// password, and on restore the network-less load container could not even
// resolve the name. A host in these variables could also be another server
// altogether. The official PostgreSQL entrypoint clears the same two
// variables for its own psql; the MySQL and MariaDB clients read
// MYSQL_HOST (MariaDB also MARIADB_HOST) the same way.
const (
	pgLocal    = `unset PGHOST PGHOSTADDR; `
	mysqlLocal = `unset MYSQL_HOST MARIADB_HOST; `
)

const pgDumpCmd = pgLocal + `pg_dumpall -U "${POSTGRES_USER:-postgres}" --quote-all-identifiers`

// mysqlAccountsMarker starts the part of a MySQL dump that re-creates the
// accounts and their grants. mysqldump never writes a raw newline inside a
// value, so this line cannot come from the data.
const mysqlAccountsMarker = "-- coolify-mirror: accounts"

// mysqlDumpCmd dumps every user database (not the system schemas, which the
// image re-creates from the same environment on the target), then the
// accounts other than root with their password hashes and grants: users
// added with CREATE USER after the first start live only in the mysql
// schema. Accounts that already exist on the target (the ones the image
// creates from its environment) get the source's password and grants.
// The MariaDB image's own healthcheck account is left alone: its password
// is generated on each server and kept in the data folder.
const mysqlDumpCmd = mysqlLocal + `set -e
P="${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}"
C=$(command -v mariadb || command -v mysql); D=$(command -v mariadb-dump || command -v mysqldump)
DBS=$(MYSQL_PWD="$P" $C -uroot -N -B -r -e "SELECT schema_name FROM information_schema.schemata WHERE schema_name NOT IN ('mysql','information_schema','performance_schema','sys')")
if [ -n "$DBS" ]; then
  set --
  while IFS= read -r db; do [ -n "$db" ] && set -- "$@" "$db"; done <<EOF
$DBS
EOF
  MYSQL_PWD="$P" $D -uroot --single-transaction --routines --events --triggers --hex-blob --databases "$@"
else
  echo "-- no user databases"
fi
echo
echo "` + mysqlAccountsMarker + `"
q() { MYSQL_PWD="$P" $C -uroot -N -B -r -e "SET SESSION print_identified_with_as_hex=ON; $1" 2>/dev/null || MYSQL_PWD="$P" $C -uroot -N -B -r -e "$1" 2>/dev/null; }
ACC=$(MYSQL_PWD="$P" $C -uroot -N -B -r -e "SELECT CONCAT(QUOTE(User),'@',QUOTE(Host)) FROM mysql.user WHERE User NOT IN ('root','','mysql.sys','mysql.session','mysql.infoschema','mariadb.sys','PUBLIC','healthcheck')" 2>/dev/null || true)
[ -n "$ACC" ] || exit 0
# MariaDB keeps roles as rows of mysql.user that SHOW CREATE USER refuses.
ROLES=$(MYSQL_PWD="$P" $C -uroot -N -B -r -e "SELECT QUOTE(User) FROM mysql.user WHERE is_role='Y' AND User<>'PUBLIC'" 2>/dev/null || true)
while IFS= read -r r; do [ -n "$r" ] && printf 'CREATE ROLE IF NOT EXISTS %s;\n' "$r"; done <<EOF
$ROLES
EOF
while IFS= read -r a; do
  [ -n "$a" ] || continue
  s=$(q "SHOW CREATE USER $a") || continue
  case "$s" in "CREATE USER "*) ;; *) continue ;; esac
  printf 'CREATE USER IF NOT EXISTS %s;\nALTER USER %s;\n' "${s#CREATE USER }" "${s#CREATE USER }"
done <<EOF
$ACC
EOF
while IFS= read -r a; do
  [ -n "$a" ] || continue
  q "SHOW GRANTS FOR $a" | while IFS= read -r g; do [ -n "$g" ] && printf '%s;\n' "$g"; done || true
done <<EOF
$ROLES
$ACC
EOF`

// saveDump streams a native dump of the container into the archive.
func saveDump(ctx context.Context, w *archive.Writer, d *DumpEntry, st *Step) error {
	if err := os.MkdirAll(filepath.Join(HomeDir, "tmp"), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Join(HomeDir, "tmp"), "dump-*.sql")
	if err != nil {
		return err
	}
	defer func() { tmp.Close(); os.Remove(tmp.Name()) }()
	if err := runDump(ctx, d, tmp, st); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return w.AddStream(d.entryName(), d.Size, tmp, nil)
}

// runDump writes the native dump of a running database to out and records
// its size.
func runDump(ctx context.Context, d *DumpEntry, out io.Writer, st *Step) error {
	cmd := pgDumpCmd
	if d.Engine == EngineMySQL {
		cmd = mysqlDumpCmd
	}
	cw := &countWriter{w: out}
	if st != nil {
		cw.fn = st.Advance
	}
	if _, err := run.Do(ctx, run.Spec{Name: "docker", Args: []string{"exec", d.Container, "sh", "-c", cmd}, Stdout: cw}); err != nil {
		return fmt.Errorf("%s dump of %s: %w", d.Engine, d.Container, err)
	}
	d.Size = cw.n
	return nil
}

type countWriter struct {
	w  io.Writer
	n  int64
	fn func(int64)
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if c.fn != nil {
		c.fn(int64(n))
	}
	return n, err
}

// --- restore ----------------------------------------------------------------------

// pendingDump is a dump extracted to disk, waiting to be loaded.
type pendingDump struct {
	DumpEntry
	file string
}

// Commands run in the temporary container a dump is loaded into: whether
// the freshly initialised server is ready, and the clients that load the
// dump (mysqlClient is completed with the client's arguments).
const (
	pgReadyCmd    = pgLocal + `pg_isready -h 127.0.0.1 -U "${POSTGRES_USER:-postgres}" >/dev/null 2>&1`
	mysqlReadyCmd = mysqlLocal + `P="${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}"; A=$(command -v mariadb-admin || command -v mysqladmin); MYSQL_PWD="$P" $A -uroot -h 127.0.0.1 --protocol=tcp ping >/dev/null 2>&1`
	pgLoadCmd     = pgLocal + `psql -X -q -U "${POSTGRES_USER:-postgres}" -d postgres -v ON_ERROR_STOP=0 -f - 2>&1 >/dev/null`
	mysqlClient   = mysqlLocal + `P="${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}"; C=$(command -v mariadb || command -v mysql); MYSQL_PWD="$P" `
)

// loadEnv is the environment of the temporary container. Variables that name
// a file (POSTGRES_PASSWORD_FILE=/run/secrets/db) are dropped: that file comes
// from another volume or a secret the temporary container does not have, and
// the image refuses to start without it. A password read that way is replaced
// by a throwaway one; the dump then sets the real one, which it contains.
func loadEnv(env []string, throwaway string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		base, isFile := strings.CutSuffix(k, "_FILE")
		if !isFile || !(strings.HasPrefix(k, "POSTGRES_") || strings.HasPrefix(k, "MYSQL_") || strings.HasPrefix(k, "MARIADB_")) {
			out = append(out, kv)
			continue
		}
		if strings.HasSuffix(base, "_PASSWORD") && envValue(env, base) == "" {
			out = append(out, base+"="+throwaway)
		}
	}
	return out
}

// loadDump initialises the (empty) data volume with a temporary container of
// the same image and environment, loads the dump and stops it cleanly.
// rename maps source names to target names (copy mode).
func loadDump(ctx context.Context, d pendingDump, rename func(string) string, st *Step) (err error) {
	vol := rename(d.Volume)
	name := "coolify-mirror-dbload-" + time.Now().Format("150405") + "-" + safeName(d.Container)
	envFile, err := os.CreateTemp(filepath.Join(HomeDir, "tmp"), "env-*")
	if err != nil {
		return err
	}
	defer os.Remove(envFile.Name())
	for _, kv := range loadEnv(d.Env, rand.Text()) {
		if !strings.ContainsAny(kv, "\n\r") {
			fmt.Fprintln(envFile, kv)
		}
	}
	envFile.Close()

	st.SetDetail("starting " + path.Base(d.Image))
	if _, err := run.Do(ctx, run.Spec{Name: "docker", Args: []string{"run", "-d", "--name", name,
		"--label", "coolify-mirror.share=dbload", "--network", "none",
		"--env-file", envFile.Name(), "-v", vol + ":" + d.DataDir, d.Image}}); err != nil {
		return fmt.Errorf("start %s to load the dump: %w", d.Image, err)
	}
	defer func() {
		cctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		// A clean shutdown flushes the data files before Coolify starts the real container.
		_, _ = run.Output(cctx, "docker", "stop", "-t", "90", name)
		_, _ = run.Output(cctx, "docker", "rm", "-f", name)
	}()

	ready := pgReadyCmd
	if d.Engine == EngineMySQL {
		ready = mysqlReadyCmd
	}
	st.SetDetail("initialising the empty database")
	deadline := time.Now().Add(5 * time.Minute)
	for {
		if _, err := run.Output(ctx, "docker", "exec", name, "sh", "-c", ready); err == nil {
			break
		}
		if running, _ := docker.State(ctx, name); !running {
			logs, _ := run.Output(ctx, "docker", "logs", "--tail", "20", name)
			return fmt.Errorf("the temporary %s container stopped while initialising:\n%s", d.Engine, logs)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return errors.Join(errors.New("the temporary database did not become ready in 5 minutes"), ctx.Err())
		}
		time.Sleep(2 * time.Second)
	}

	f, err := os.Open(d.file)
	if err != nil {
		return err
	}
	defer f.Close()
	st.SetDetail("loading the dump")
	in := io.TeeReader(f, advanceWriter(st.Advance))
	if d.Engine == EngineMySQL {
		off, accounts := markerOffset(d.file, mysqlAccountsMarker)
		data := in
		if accounts {
			data = io.TeeReader(io.LimitReader(f, off), advanceWriter(st.Advance))
		}
		if _, err = run.Do(ctx, run.Spec{Name: "docker", Args: []string{"exec", "-i", name, "sh", "-c", mysqlClient + `exec $C -uroot`}, Stdin: data}); err != nil || !accounts {
			return err
		}
		// Accounts: one that cannot be re-created (a role this server
		// version does not know, say) must not undo the loaded data.
		st.SetDetail("re-creating database accounts")
		out, aerr := run.Do(ctx, run.Spec{Name: "docker", Args: []string{"exec", "-i", name, "sh", "-c", mysqlClient + `$C -uroot --force 2>&1 >/dev/null`}, Stdin: in})
		var bad []string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "ERROR") {
				bad = append(bad, strings.TrimSpace(line))
			}
		}
		if len(bad) == 0 && aerr != nil {
			bad = append(bad, aerr.Error())
		}
		if len(bad) > 0 {
			if len(bad) > 3 {
				bad = append(bad[:3], fmt.Sprintf("… %d more", len(bad)-3))
			}
			st.p.Warn("%s: some database accounts or grants could not be re-created; check them: %s", d.Container, strings.Join(bad, "; "))
		}
		return nil
	}
	// pg_dumpall re-creates the roles and databases the image just created
	// from the same environment: those "already exists" errors are expected,
	// anything else fails the restore.
	out, err := run.Do(ctx, run.Spec{Name: "docker", Args: []string{"exec", "-i", name, "sh", "-c", pgLoadCmd}, Stdin: in})
	if err != nil {
		return err
	}
	var bad []string
	sc := bufio.NewScanner(strings.NewReader(string(out)))
	for sc.Scan() {
		line := sc.Text()
		if strings.Contains(line, "ERROR:") && !strings.Contains(line, "already exists") {
			bad = append(bad, strings.TrimSpace(line))
		}
	}
	if len(bad) > 0 {
		if len(bad) > 5 {
			bad = append(bad[:5], fmt.Sprintf("… %d more", len(bad)-5))
		}
		return fmt.Errorf("loading the dump into %s failed:\n%s", d.Container, strings.Join(bad, "\n"))
	}
	return nil
}

type advanceWriter func(int64)

func (a advanceWriter) Write(p []byte) (int, error) { a(int64(len(p))); return len(p), nil }

// loadDumps loads every extracted dump; the files are removed afterwards.
func loadDumps(ctx context.Context, dumps []pendingDump, rename func(string) string, steps map[string]*Step) error {
	defer func() {
		for _, d := range dumps {
			_ = os.Remove(d.file)
		}
	}()
	for _, d := range dumps {
		st := steps[d.Container]
		st.Begin("")
		if err := loadDump(ctx, d, rename, st); err != nil {
			st.Fail(err)
			return err
		}
		size := d.Size
		if fi, err := os.Stat(d.file); err == nil {
			size = fi.Size()
		}
		st.Finish(HumanBytes(size))
	}
	return nil
}

// extractDump writes a dump entry to a private file for loadDumps.
func extractDump(man *Manifest, name string, r io.Reader) (*pendingDump, error) {
	for _, d := range man.Dumps {
		if d.entryName() != name {
			continue
		}
		if err := os.MkdirAll(filepath.Join(HomeDir, "tmp"), 0o700); err != nil {
			return nil, err
		}
		f, err := os.CreateTemp(filepath.Join(HomeDir, "tmp"), "load-*.sql")
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(f, r)
		f.Close()
		if err != nil {
			os.Remove(f.Name())
			return nil, err
		}
		return &pendingDump{DumpEntry: d, file: f.Name()}, nil
	}
	return nil, fmt.Errorf("unexpected dump %s in backup", name)
}

// markerOffset finds the line that is exactly marker and returns where it
// starts. It reads the file once; lines may be longer than the buffer.
func markerOffset(file, marker string) (int64, bool) {
	f, err := os.Open(file)
	if err != nil {
		return 0, false
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	var pos int64
	lineStart := true
	for {
		line, err := r.ReadSlice('\n')
		if lineStart && err == nil && strings.TrimRight(string(line), "\r\n") == marker {
			return pos, true
		}
		pos += int64(len(line))
		lineStart = err == nil
		if err != nil && err != bufio.ErrBufferFull {
			return 0, false
		}
	}
}
