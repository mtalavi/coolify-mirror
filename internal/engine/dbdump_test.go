package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fakeDBClients puts stand-ins for the database clients first in PATH. Each
// fails the way the real one does when its host variables send it away
// from the local server (Plane's PostgreSQL has PGHOST=plane-db) and
// otherwise succeeds without output.
func fakeDBClients(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	const script = `#!/bin/sh
for v in VARS; do
  if [ -n "$v" ]; then
    echo "$(basename "$0"): connection to server at \"$v\" failed" >&2
    exit 2
  fi
done
exit 0
`
	clients := map[string]string{
		`"$PGHOST" "$PGHOSTADDR"`:       "pg_dumpall psql pg_isready",
		`"$MYSQL_HOST" "$MARIADB_HOST"`: "mysql mariadb mysqldump mariadb-dump mysqladmin mariadb-admin",
	}
	for vars, bins := range clients {
		for _, bin := range strings.Fields(bins) {
			body := strings.Replace(script, "VARS", vars, 1)
			if err := os.WriteFile(filepath.Join(dir, bin), []byte(body), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

// Every command run inside a database container must reach the server of
// that container, even when its environment names a host (issue #58).
func TestDBCommandsIgnoreClientHostVariables(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	bin := fakeDBClients(t)
	cmds := map[string]string{
		"pgDumpCmd":     pgDumpCmd,
		"pgReadyCmd":    pgReadyCmd,
		"pgLoadCmd":     pgLoadCmd,
		"pgStateCmd":    pgStateCmd,
		"pgQueryCmd":    pgQueryCmd,
		"mysqlDumpCmd":  mysqlDumpCmd,
		"mysqlReadyCmd": mysqlReadyCmd,
		"mysqlLoad":     mysqlClient + `exec $C -uroot`,
		"mysqlAccounts": mysqlClient + `$C -uroot --force`,
		"mysqlStateCmd": mysqlStateCmd,
	}
	// The database container's environment as Coolify's Plane template sets
	// it, plus a MySQL stack that shares its app's MYSQL_HOST.
	env := append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"PGHOST=plane-db", "PGHOSTADDR=10.0.5.11", "PGDATABASE=plane",
		"POSTGRES_USER=plane", "POSTGRES_PASSWORD=secret", "POSTGRES_DB=plane",
		"MYSQL_HOST=app-db", "MARIADB_HOST=app-db", "MYSQL_ROOT_PASSWORD=secret",
		"CM_SQL=select 1")
	for name, cmd := range cmds {
		c := exec.Command("sh", "-c", cmd)
		c.Env = env
		c.Stdin = strings.NewReader("")
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%s follows the host variables: %v\n%s", name, err, out)
		}
	}
}
