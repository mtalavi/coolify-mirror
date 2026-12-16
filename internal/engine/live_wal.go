package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/run"
)

// The change log option of the live backup, for PostgreSQL.
//
// A dump of a large database every few seconds is too heavy. With this
// option the database keeps running untouched and coolify-mirror follows
// its write-ahead log instead:
//
//   - a helper container next to the database (same image, same network
//     namespace) receives the log as it is written (pg_receivewal);
//   - a base copy of the data directory is taken once (pg_basebackup) and
//     again once a day, or when the log outgrows it;
//   - what is uploaded is the base copy with the received log inside its
//     pg_wal folder: a data directory PostgreSQL itself brings to the last
//     received change when it starts.
//
// Nothing in the database is changed: no replication slot (a stopped helper
// can never fill the database's disk), no setting, no restart. When the
// helper falls so far behind that the server has recycled the log, a new
// base copy is taken.
//
//	LIVE/<job>/wal/<container>/vol/…   the volume as it is restored (base copy)
//	LIVE/<job>/wal/<container>/wal/    the log as received

const (
	walBaseMaxAge = 24 * time.Hour
	walMinSpool   = 1 << 30 // the log may grow to this (or 3x the base copy) before a new base copy
)

var walSegment = regexp.MustCompile(`^[0-9A-F]{24}$`)

// WALCover keeps the base copies and the received logs of one live job.
type WALCover struct {
	Job  string
	Only map[string]bool // container names or resource uuids; nil = every PostgreSQL
	Log  func(format string, a ...any)
}

func (w *WALCover) dir() string { return filepath.Join(LiveDir, w.Job, "wal") }

func (w *WALCover) logf(format string, a ...any) {
	if w.Log != nil {
		w.Log(format, a...)
	}
}

func helperName(container string) string {
	n := "cm-wal-" + safeName(container)
	if len(n) > 60 {
		n = n[:60]
	}
	return n
}

type pgTarget struct {
	d            *DumpEntry
	id, started  string // the database container
	image        string
	user, pass   string
	pgdata, rel  string // data directory in the container, and relative to the volume
	owner        string // uid:gid of the data directory
	cdir         string
	vol, wal     string
	helper       string
	dataDirLocal string // vol/rel
}

// Physical is the RepoJob.Physical hook: for a covered PostgreSQL it makes
// sure the log is being received and a base copy exists, brings the copy's
// pg_wal folder up to date and returns the directory to save.
func (w *WALCover) Physical(ctx context.Context, d *DumpEntry) (string, error) {
	if d.Engine != EnginePostgres {
		return "", nil
	}
	if w.Only != nil && !w.Only[d.Container] && !w.Only[d.Owner] {
		return "", nil
	}
	t, err := w.target(ctx, d)
	if err != nil {
		return "", err
	}
	rebase, err := w.ensureHelper(ctx, t)
	if err != nil {
		return "", err
	}
	if rebase || w.baseDue(t) {
		if err := w.makeBase(ctx, t); err != nil {
			return "", err
		}
	}
	if err := w.syncLog(t); err != nil {
		return "", err
	}
	return t.vol, nil
}

func (w *WALCover) target(ctx context.Context, d *DumpEntry) (*pgTarget, error) {
	out, err := run.Text(ctx, "docker", "inspect", "--format", "{{.Id}} {{.State.StartedAt}} {{.Image}}", d.Container)
	if err != nil {
		return nil, err
	}
	f := strings.Fields(out)
	if len(f) != 3 {
		return nil, fmt.Errorf("unexpected docker inspect answer for %s", d.Container)
	}
	t := &pgTarget{d: d, id: f[0], started: f[1], image: f[2], helper: helperName(d.Container)}
	t.user = envValue(d.Env, "POSTGRES_USER")
	if t.user == "" {
		t.user = "postgres"
	}
	t.pass = envValue(d.Env, "POSTGRES_PASSWORD")
	t.pgdata = envValue(d.Env, "PGDATA")
	if t.pgdata == "" {
		t.pgdata = "/var/lib/postgresql/data"
	}
	rel, err := filepath.Rel(d.DataDir, t.pgdata)
	if err != nil || strings.HasPrefix(rel, "..") {
		return nil, fmt.Errorf("the data directory %s is not inside the volume mounted at %s", t.pgdata, d.DataDir)
	}
	t.rel = rel
	own, err := run.Text(ctx, "docker", "exec", d.Container, "stat", "-c", "%u:%g", t.pgdata)
	if err != nil {
		return nil, err
	}
	t.owner = strings.TrimSpace(own)
	if v, err := run.Text(ctx, "docker", "exec", d.Container, "cat", filepath.Join(t.pgdata, "PG_VERSION")); err == nil {
		var major int
		fmt.Sscanf(strings.TrimSpace(v), "%d", &major)
		if major < 12 {
			return nil, fmt.Errorf("PostgreSQL %s is too old for the change log option (12 or newer)", strings.TrimSpace(v))
		}
	}
	t.cdir = filepath.Join(w.dir(), safeName(d.Container))
	t.vol = filepath.Join(t.cdir, "vol")
	t.wal = filepath.Join(t.cdir, "wal")
	t.dataDirLocal = filepath.Join(t.vol, t.rel)
	return t, nil
}

func chownTo(owner string, paths ...string) {
	var uid, gid int
	if _, err := fmt.Sscanf(owner, "%d:%d", &uid, &gid); err != nil {
		return
	}
	for _, p := range paths {
		// Only when it differs: a chown changes the file's change time, and
		// the repository would see the folder as changed on every run.
		if fi, err := os.Lstat(p); err == nil {
			if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) == uid && int(st.Gid) == gid {
				continue
			}
		}
		_ = os.Chown(p, uid, gid)
	}
}

// ensureHelper keeps the log receiver running next to the database. It
// reports rebase when the received log has a hole (the receiver was away
// for too long) or was never started.
func (w *WALCover) ensureHelper(ctx context.Context, t *pgTarget) (rebase bool, err error) {
	if err := os.MkdirAll(t.wal, 0o700); err != nil {
		return false, err
	}
	chownTo(t.owner, t.cdir, t.wal)
	state, _ := run.Text(ctx, "docker", "inspect", "--format",
		`{{.State.Running}} {{index .Config.Labels "coolify-mirror.wal-of"}} {{.State.StartedAt}}`, t.helper)
	f := strings.Fields(state)
	if len(f) == 3 && f[0] == "true" && f[1] == t.id && f[2] > t.started {
		return false, nil
	}
	if len(f) == 3 {
		// It stopped, or the database was restarted or redeployed (its
		// network namespace is a new one). Why it stopped decides the rest.
		logs, _ := run.Text(ctx, "docker", "logs", "--tail", "20", t.helper)
		if strings.Contains(logs, "has already been removed") || strings.Contains(logs, "unexpected termination of replication stream") && strings.Contains(logs, "requested WAL segment") {
			rebase = true
		}
		_, _ = run.Text(ctx, "docker", "rm", "-f", t.helper)
	} else {
		rebase = true // first start: the log received before has no base copy
	}
	if rebase {
		clearDir(t.wal)
	}
	args := []string{"run", "-d", "--name", t.helper,
		"--label", "coolify-mirror.live=" + w.Job, "--label", "coolify-mirror.wal-of=" + t.id,
		"--network", "container:" + t.id, "--user", t.owner, "--restart", "no",
		"-e", "PGPASSWORD=" + t.pass, "-v", t.wal + ":/wal",
		"--entrypoint", "pg_receivewal", t.image,
		"-h", "127.0.0.1", "-U", t.user, "-D", "/wal", "--no-password", "--synchronous"}
	if _, err := run.Text(ctx, "docker", args...); err != nil {
		return false, fmt.Errorf("start the log receiver: %w", err)
	}
	// It is streaming once the first segment file appears.
	deadline := time.Now().Add(40 * time.Second)
	for {
		if es, _ := os.ReadDir(t.wal); len(es) > 0 {
			w.logf("%s: receiving the change log", t.d.Container)
			return rebase, nil
		}
		if st, _ := run.Text(ctx, "docker", "inspect", "--format", "{{.State.Running}}", t.helper); strings.TrimSpace(st) != "true" || time.Now().After(deadline) {
			logs, _ := run.Text(ctx, "docker", "logs", "--tail", "5", t.helper)
			_, _ = run.Text(ctx, "docker", "rm", "-f", t.helper)
			if strings.Contains(logs, "no pg_hba.conf entry") || strings.Contains(logs, "authentication failed") {
				return false, errors.New("the database refuses replication connections from 127.0.0.1 (pg_hba.conf)")
			}
			return false, fmt.Errorf("the log receiver did not start: %s", firstLine(strings.TrimSpace(logs)))
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// pgQueryCmd runs the query in $CM_SQL with the database's own client.
const pgQueryCmd = pgLocal + `psql -U "${POSTGRES_USER:-postgres}" -d postgres -Atc "$CM_SQL" 2>/dev/null || psql -U "${POSTGRES_USER:-postgres}" -d "${POSTGRES_DB:-${POSTGRES_USER:-postgres}}" -Atc "$CM_SQL"`

// pgQuery runs one query in a PostgreSQL container and returns its answer.
func pgQuery(ctx context.Context, container, sql string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := run.Text(cctx, "docker", "exec", "-e", "CM_SQL="+sql, container, "sh", "-c", pgQueryCmd)
	return strings.TrimSpace(out), err
}

func clearDir(dir string) {
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		_ = os.RemoveAll(filepath.Join(dir, e.Name()))
	}
}

// baseDue reports whether a (new) base copy is needed.
func (w *WALCover) baseDue(t *pgTarget) bool {
	fi, err := os.Stat(filepath.Join(t.dataDirLocal, "backup_label"))
	if err != nil {
		return true
	}
	if time.Since(fi.ModTime()) > walBaseMaxAge {
		return true
	}
	limit := 3 * dirSize(t.vol)
	if limit < walMinSpool {
		limit = walMinSpool
	}
	return dirSize(t.wal) > limit
}

// makeBase takes a base copy into vol.new, waits until the log received
// covers it, then puts it in place of the old one and drops the log from
// before it.
func (w *WALCover) makeBase(ctx context.Context, t *pgTarget) error {
	w.logf("%s: taking a base copy of the database", t.d.Container)
	tmp := filepath.Join(t.cdir, "vol.new")
	_ = os.RemoveAll(tmp)
	// The folders above the data directory, owned like the database's.
	p := tmp
	if err := os.MkdirAll(p, 0o755); err != nil {
		return err
	}
	chownTo(t.owner, p)
	if t.rel != "." {
		parts := strings.Split(filepath.Dir(t.rel), string(filepath.Separator))
		for _, part := range parts {
			if part == "." {
				continue
			}
			p = filepath.Join(p, part)
			if err := os.Mkdir(p, 0o755); err != nil {
				return err
			}
			chownTo(t.owner, p)
		}
	}
	target := "/spool/vol.new"
	if t.rel != "." {
		target += "/" + filepath.ToSlash(t.rel)
	} else {
		// pg_basebackup wants an empty or missing directory it may write to.
		_ = os.Chmod(tmp, 0o700)
	}
	args := []string{"run", "--rm", "--network", "container:" + t.id, "--user", t.owner,
		"-e", "PGPASSWORD=" + t.pass, "-v", t.cdir + ":/spool",
		"--entrypoint", "pg_basebackup", t.image,
		"-h", "127.0.0.1", "-U", t.user, "-D", target, "-Fp", "-X", "none", "-c", "fast", "--no-password"}
	if _, err := run.Text(ctx, "docker", args...); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("base copy: %w", err)
	}
	newData := filepath.Join(tmp, t.rel)
	start, err := labelStart(filepath.Join(newData, "backup_label"))
	if err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	// The copy is restorable once the log received covers its end: wait
	// until the receiver has written everything the server had flushed when
	// the copy finished.
	end, err := pgQuery(ctx, t.d.Container, "select pg_current_wal_flush_lsn()")
	if err != nil || !strings.Contains(end, "/") {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("read the log position: %v %s", err, end)
	}
	deadline := time.Now().Add(2 * time.Minute)
	for {
		got, _ := pgQuery(ctx, t.d.Container, "select coalesce(bool_or(flush_lsn >= '"+end+"'), false) from pg_stat_replication where application_name = 'pg_receivewal'")
		if got == "t" {
			break
		}
		if time.Now().After(deadline) {
			_ = os.RemoveAll(tmp)
			return fmt.Errorf("the log receiver did not reach %s", end)
		}
		select {
		case <-ctx.Done():
			_ = os.RemoveAll(tmp)
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if _, err := os.Stat(filepath.Join(t.wal, start)); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("the received log does not reach back to the base copy (%s)", start)
	}
	old := filepath.Join(t.cdir, "vol.old")
	_ = os.RemoveAll(old)
	if _, err := os.Stat(t.vol); err == nil {
		if err := os.Rename(t.vol, old); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, t.vol); err != nil {
		return err
	}
	_ = os.RemoveAll(old)
	// The log from before the new base copy is no longer needed.
	es, _ := os.ReadDir(t.wal)
	for _, e := range es {
		name := strings.TrimSuffix(e.Name(), ".partial")
		if walSegment.MatchString(name) && name[8:] < start[8:] {
			_ = os.Remove(filepath.Join(t.wal, e.Name()))
		}
	}
	w.logf("%s: base copy ready (%s)", t.d.Container, HumanBytes(dirSize(t.vol)))
	return nil
}

var labelFile = regexp.MustCompile(`START WAL LOCATION: [0-9A-F/]+ \(file ([0-9A-F]{24})\)`)

// labelStart reads the first log segment a base copy needs.
func labelStart(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("the base copy has no backup_label: %w", err)
	}
	m := labelFile.FindSubmatch(b)
	if m == nil {
		return "", errors.New("backup_label names no start segment")
	}
	return string(m[1]), nil
}

// syncLog makes the pg_wal folder of the base copy hold the log received
// so far: finished segments as hard links, the one being written as a copy
// under its final name.
func (w *WALCover) syncLog(t *pgTarget) error {
	start, err := labelStart(filepath.Join(t.dataDirLocal, "backup_label"))
	if err != nil {
		return err
	}
	dst := filepath.Join(t.dataDirLocal, "pg_wal")
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	chownTo(t.owner, dst)
	es, err := os.ReadDir(t.wal)
	if err != nil {
		return err
	}
	want := map[string]string{} // final name -> source file
	var names []string
	for _, e := range es {
		name := strings.TrimSuffix(e.Name(), ".partial")
		if !walSegment.MatchString(name) || name[8:] < start[8:] {
			continue
		}
		if _, dup := want[name]; dup && strings.HasSuffix(e.Name(), ".partial") {
			continue // the finished file wins
		}
		want[name] = e.Name()
		names = append(names, name)
	}
	if _, ok := want[start]; !ok {
		return fmt.Errorf("the received log does not reach back to the base copy (%s)", start)
	}
	// A hole in the sequence would stop the replay there: keep only the
	// unbroken run from the start.
	sort.Strings(names)
	have, _ := os.ReadDir(dst)
	for _, e := range have {
		if walSegment.MatchString(e.Name()) {
			if src, ok := want[e.Name()]; ok {
				if strings.HasSuffix(src, ".partial") {
					continue // refreshed below when it was written to
				}
				if sameFile(filepath.Join(dst, e.Name()), filepath.Join(t.wal, src)) {
					delete(want, e.Name())
					continue
				}
			}
			_ = os.Remove(filepath.Join(dst, e.Name()))
		}
	}
	for name, src := range want {
		from, to := filepath.Join(t.wal, src), filepath.Join(dst, name)
		if strings.HasSuffix(src, ".partial") {
			// Same time stamp as the last copy: nothing was written since.
			sfi, serr := os.Stat(from)
			if dfi, derr := os.Stat(to); serr == nil && derr == nil && dfi.ModTime().Equal(sfi.ModTime()) && dfi.Size() == sfi.Size() {
				continue
			}
			if err := copyFile(from, to); err != nil {
				if os.IsNotExist(err) {
					// It was finished this instant: take the finished file.
					if err2 := os.Link(filepath.Join(t.wal, name), to); err2 == nil {
						continue
					}
				}
				return err
			}
			chownTo(t.owner, to)
			if serr == nil {
				_ = os.Chtimes(to, sfi.ModTime(), sfi.ModTime())
			}
			continue
		}
		if err := os.Link(from, to); err != nil {
			return err
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	fa, err1 := os.Stat(a)
	fb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(fa, fb)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(to + ".tmp")
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(to+".tmp", to)
}

// RemoveWALHelpers stops the log receivers of a live job.
func RemoveWALHelpers(ctx context.Context, job string) {
	out, err := run.Text(ctx, "docker", "ps", "-aq", "--filter", "label=coolify-mirror.live="+job)
	if err != nil {
		return
	}
	for _, id := range strings.Fields(out) {
		_, _ = run.Text(ctx, "docker", "rm", "-f", id)
	}
}
