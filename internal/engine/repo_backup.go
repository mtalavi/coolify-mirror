package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/coolify"
	"github.com/mtalavi/coolify-mirror/internal/docker"
	"github.com/mtalavi/coolify-mirror/internal/run"
)

// entrySink receives the small records of a backup: the backup file itself,
// or the stage directory of an incremental backup.
type entrySink interface {
	AddBytes(name string, data []byte) error
	AddStream(name string, size int64, r io.Reader, progress func(int64)) error
}

// dirSink writes the records as plain files under dir, in the order given:
// the repository encrypts them, and stores only what changed since the last
// backup (a re-encrypted file would look new every time).
type dirSink struct {
	dir   string
	names []string
}

func (d *dirSink) create(name string) (*os.File, error) {
	p := filepath.Join(d.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return nil, err
	}
	d.names = append(d.names, name)
	return os.OpenFile(p, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
}

func (d *dirSink) AddBytes(name string, data []byte) error {
	f, err := d.create(name)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func (d *dirSink) AddStream(name string, size int64, r io.Reader, progress func(int64)) error {
	f, err := d.create(name)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(r, size))
	if err == nil && n != size {
		err = fmt.Errorf("%s: short read (%d of %d bytes)", name, n, size)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// stageDirOf is where a job keeps the small parts of its backup while the
// repository reads them. A live job keeps them between its runs, so a
// database that did not change is not dumped again.
func stageDirOf(job *RepoJob) string {
	if job.Live {
		return filepath.Join(LiveDir, strings.TrimPrefix(job.Job, "live-"), "stage")
	}
	return StageDir
}

const (
	pgStateCmd    = pgLocal + `psql -U "${POSTGRES_USER:-postgres}" -d "${POSTGRES_DB:-${POSTGRES_USER:-postgres}}" -Atc "select pg_current_wal_insert_lsn()" 2>/dev/null || psql -U "${POSTGRES_USER:-postgres}" -d postgres -Atc "select pg_current_wal_insert_lsn()"`
	mysqlStateCmd = mysqlLocal + `P="${MARIADB_ROOT_PASSWORD:-$MYSQL_ROOT_PASSWORD}"; C=$(command -v mariadb || command -v mysql); MYSQL_PWD="$P" $C -uroot -N -B -e "SHOW GLOBAL STATUS WHERE Variable_name IN ('Innodb_os_log_written','Innodb_lsn_current','Innodb_redo_log_current_lsn')"`
)

// dumpState is a cheap fingerprint of a database's write position: while it
// stays the same, the last dump is still current.
func dumpState(ctx context.Context, d *DumpEntry) string {
	cmd := pgStateCmd
	if d.Engine == EngineMySQL {
		cmd = mysqlStateCmd
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := run.Output(cctx, "docker", "exec", d.Container, "sh", "-c", cmd)
	s := strings.Join(strings.Fields(string(out)), " ")
	if err != nil || s == "" {
		return ""
	}
	return s
}

// dumpMaxAge: a live job dumps a database again after this long even when
// its write position did not move (tables of engines without a log).
const dumpMaxAge = 30 * time.Minute

// toRepo saves the backup into the incremental repository of the
// destination. The small parts (records, dumps, kept images) are written to
// the stage directory; volumes and folders are read where they are. Two
// passes keep the pause short: the first uploads what changed while the
// containers run, the second - with them paused - only what changed since.
func (b *backupper) toRepo(ctx context.Context, start time.Time) (res *BackupResult, err error) {
	rj := b.req.Repo
	job := rj.Job
	if job == "" {
		job = "manual"
	}
	pr := b.pr
	stOpen := pr.Add("Open the repository at "+rj.Dest, 0)
	stDB := pr.Add("Save Coolify database", 0)
	var trees []repoTree
	var treeItems []*saveItem
	for _, it := range b.items {
		switch it.kind {
		case "dump":
			it.step = pr.Add("Database dump "+it.dump.Container, 0)
		case "image":
			it.step = pr.Add(imageTitle(it.img.Refs), it.img.Size)
		case "path":
			t := repoTree{Prefix: prefixPaths + it.path.Path, Root: it.path.Path}
			if it.path.Path == filepath.Join(coolify.BaseDir, "ssh") {
				t.Skip = "mux"
			}
			trees = append(trees, t)
			treeItems = append(treeItems, it)
		case "volume":
			if it.vol.External || it.vol.Dumped {
				continue
			}
			if it.physical != "" {
				// A database kept as its own base copy plus its change log.
				trees = append(trees, repoTree{Prefix: prefixVolumes + "/" + it.vol.Name, Root: it.physical})
				continue
			}
			trees = append(trees, repoTree{Prefix: prefixVolumes + "/" + it.vol.Name, Root: it.mountpoint})
			treeItems = append(treeItems, it)
		}
	}
	// A database followed by its change log: bring its copy up to date.
	if rj.Physical != nil {
		for _, it := range b.items {
			if it.kind == "volume" && it.physDump != nil {
				root, err := rj.Physical(ctx, it.physDump)
				if err != nil || root == "" {
					return nil, fmt.Errorf("%s: the change log cannot be followed: %v", it.physDump.Container, err)
				}
				it.physical = root
			}
		}
	}
	live := b.req.Consistency == ConsistencyLive
	sess := rj.session
	var stWarm *Step
	if !live && len(treeItems) > 0 {
		stWarm = pr.Add("Upload what changed (containers keep running)", b.man.TotalBytes)
	}
	finalTitle := "Final pass, containers paused for a moment"
	if live {
		finalTitle = "Upload what changed"
	}
	stFinal := pr.Add(finalTitle, 0)
	rotate := sess == nil || time.Since(sess.rotated) > liveRotateEvery
	var stKeep *Step
	if rotate {
		stKeep = pr.Add("Remove older snapshots", 0)
	}

	stOpen.Begin("")
	repo, err := OpenRepoForBackup(ctx, rj.Dest, b.in.Hostname)
	if err != nil {
		stOpen.Fail(err)
		return nil, err
	}
	parent := rj.Parent
	if parent == "" {
		snaps, err := repo.Snapshots(ctx)
		if err != nil {
			stOpen.Fail(err)
			return nil, err
		}
		for _, s := range snaps {
			if s.Job() == job && s.Mode() == b.req.Mode {
				parent = s.ID
				break
			}
		}
		stOpen.Finish(fmt.Sprintf("%d snapshot(s) there", len(snaps)))
	} else {
		stOpen.Finish("continuing after snapshot " + shortID(parent))
	}

	stage := stageDirOf(rj)
	if !rj.Live {
		_ = os.RemoveAll(stage)
		defer os.RemoveAll(stage)
	}
	if err = os.MkdirAll(stage, 0o700); err != nil {
		return nil, err
	}
	idx := repoIndex{Format: FormatName, Trees: trees}

	// Dumps and kept images: plain files, so the repository stores only
	// their changed parts.
	imgIndex := 0
	keepFiles := map[string]bool{}
	var known map[string]string // images already in the repository
	var imageTags []string
	var imagesUp int64
	for _, it := range b.items {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		switch it.kind {
		case "dump":
			rel := it.dump.entryName()
			keepFiles[rel], keepFiles[rel+".state"] = true, true
			file := filepath.Join(stage, filepath.FromSlash(rel))
			state := ""
			if rj.Live {
				state = dumpState(ctx, it.dump)
				if old, err := os.ReadFile(file + ".state"); err == nil && state != "" && string(old) == state {
					if fi, err := os.Stat(file); err == nil && time.Since(fi.ModTime()) < dumpMaxAge {
						it.dump.Size = fi.Size()
						idx.Dumps = append(idx.Dumps, repoFile{Entry: rel, File: rel, Size: fi.Size()})
						it.step.Begin("")
						it.step.Finish("unchanged since the last dump")
						continue
					}
				}
			}
			it.step.Begin(it.dump.Engine + " dump, database keeps running")
			if err = writeStage(stage, rel, func(f *os.File) error { return runDump(ctx, it.dump, f, it.step) }); err != nil {
				it.step.Fail(err)
				return nil, err
			}
			if rj.Live {
				keepFiles[rel+".state"] = true
				_ = os.WriteFile(file+".state", []byte(state), 0o600)
			}
			idx.Dumps = append(idx.Dumps, repoFile{Entry: rel, File: rel, Size: it.dump.Size})
			it.step.Finish(HumanBytes(it.dump.Size))
		case "image":
			entry := fmt.Sprintf("%s/%d", prefixImages, imgIndex)
			imgIndex++
			ids := imageIDs(ctx, it.img.Refs)
			key := imageKey(it.img.Refs, ids)
			if ids == "" {
				key = imageKey(it.img.Refs, time.Now().String()) // unknown contents: store it again
			}
			idx.Images = append(idx.Images, repoFile{Entry: entry, Image: key, Size: it.img.Size})
			imageTags = append(imageTags, tagImageKey+key)
			if known == nil {
				if sess != nil && sess.images != nil {
					known = sess.images
				} else if known, err = repo.imageSnapshots(ctx); err != nil {
					return nil, err
				}
			}
			it.step.Begin("")
			if _, ok := known[key]; ok {
				it.step.Finish("already in the repository")
				continue
			}
			it.step.SetDetail("docker save, into the repository")
			id, packed, serr := repo.saveImage(ctx, key, it.img.Refs, it.step)
			imagesUp += packed
			if serr != nil {
				err = serr
				it.step.Fail(err)
				return nil, fmt.Errorf("save images: %w", err)
			}
			known[key] = id
			it.step.Finish(HumanBytes(it.img.Size) + " · " + HumanBytes(packed) + " uploaded")
		}
	}
	if sess != nil && known != nil {
		sess.images = known
	}
	// The manifest lists the dumps with their sizes.
	b.man.Dumps = nil
	for _, it := range b.items {
		if it.kind == "dump" {
			b.man.Dumps = append(b.man.Dumps, *it.dump)
		}
	}
	cfg, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	b.man.RecoveryKeys = cfg.RecoveryKeys

	// The records, as plain files in the order a backup file has them. A
	// live run keeps them for a few minutes: they change rarely, and a run
	// in which nothing changed then uploads nothing at all.
	recDir := filepath.Join(stage, "records")
	refresh := sess == nil || sess.records == nil || time.Since(sess.recordsAt) > liveRecordsEvery
	if !refresh {
		for _, name := range sess.records {
			if _, err := os.Stat(filepath.Join(recDir, filepath.FromSlash(name))); err != nil {
				refresh = true
			}
		}
	}
	if refresh {
		stDB.Begin("")
		b.man.CreatedAt = time.Now().UTC()
		_ = os.RemoveAll(recDir)
		sink := &dirSink{dir: recDir}
		manJSON, _ := json.MarshalIndent(b.man, "", " ")
		if err = sink.AddBytes(entryManifest, manJSON); err == nil && b.bundle != nil {
			err = sink.AddBytes(entryTransfer, b.bundle)
		}
		if err == nil {
			err = b.saveDatabase(ctx, sink, stDB)
		}
		if err != nil {
			stDB.Fail(err)
			return nil, err
		}
		idx.Records = sink.names
		if sess != nil {
			sess.records, sess.recordsAt = sink.names, time.Now()
		}
	} else {
		idx.Records = sess.records
		stDB.Begin("")
		stDB.Finish("kept from " + HumanDuration(time.Since(sess.recordsAt)) + " ago")
	}
	ij, _ := json.MarshalIndent(idx, "", " ")
	if err = writeIfChanged(filepath.Join(stage, repoIndexName), ij); err != nil {
		return nil, err
	}
	if rj.Live {
		pruneStage(stage, keepFiles)
	}

	var roots, excludes []string
	for _, t := range trees {
		roots = append(roots, t.Root)
		if t.Skip != "" {
			excludes = append(excludes, filepath.Join(t.Root, t.Skip))
		}
	}
	jobTag := "job-" + job
	var uploaded int64
	warmID := ""
	if stWarm != nil {
		stWarm.Begin("")
		sum, err := repo.backupPathsFrom(ctx, parent, roots, excludes, []string{tagWarm, jobTag}, stWarm, pr.Warn)
		if err != nil {
			stWarm.Fail(err)
			return nil, fmt.Errorf("upload to the repository: %w", err)
		}
		warmID, uploaded = sum.SnapshotID, sum.Packed
		parent = warmID
		stWarm.Finish(fmt.Sprintf("%s read · %s uploaded", HumanBytes(sum.Processed), HumanBytes(sum.Packed)))
	}

	// Pause (or stop) everything that writes into the data, for the short
	// final pass.
	var frozen []string
	if !live {
		seen := map[string]bool{}
		for _, it := range treeItems {
			var users []string
			if it.kind == "volume" {
				users, _ = volumeUsers(ctx, it.vol.Name)
			} else {
				users, _ = docker.BindUsers(ctx, it.path.Path)
			}
			for _, u := range users {
				if !seen[u] {
					seen[u] = true
					frozen = append(frozen, u)
				}
			}
		}
		sort.Strings(frozen)
	}
	stFinal.Begin("")
	if len(frozen) > 0 {
		stFinal.SetDetail(fmt.Sprintf("%s %d container(s)", b.req.Consistency, len(frozen)))
		savePaused(b.req.Consistency, frozen)
		var ferr error
		if b.req.Consistency == ConsistencyStop {
			ferr = docker.Stop(ctx, frozen...)
		} else {
			ferr = docker.Pause(ctx, frozen...)
		}
		if ferr != nil {
			pr.Warn("could not %s every container (%v); the rest is copied live", b.req.Consistency, ferr)
		}
	}
	var extra []string
	if rj.Live && parent != "" {
		// Nothing changed since the last run: no new snapshot, nothing sent.
		extra = append(extra, "--skip-if-unchanged")
	}
	sum, err := repo.backupPathsFrom(ctx, parent, append([]string{stage}, roots...), excludes,
		append([]string{tagBackup, b.req.Mode, jobTag}, imageTags...), stFinal, pr.Warn, extra...)
	if rerr := resume(b.req.Consistency, frozen); rerr != nil {
		pr.Warn("%v", rerr)
	}
	if err != nil {
		stFinal.Fail(err)
		return nil, fmt.Errorf("upload to the repository: %w", err)
	}
	path := RepoPath(rj.Dest, b.in.Hostname)
	if sum.SnapshotID == "" {
		stFinal.Finish("nothing changed")
		return &BackupResult{Path: path, Repo: path, Snapshot: parent, Unchanged: true, RawBytes: sum.Processed,
			Duration: time.Since(start), Manifest: b.man}, nil
	}
	uploaded += sum.Packed + imagesUp
	stFinal.Finish(fmt.Sprintf("snapshot %s · %s uploaded", shortID(sum.SnapshotID), HumanBytes(uploaded)))
	if !rotate {
		return &BackupResult{Path: path, Repo: path, Snapshot: sum.SnapshotID, Uploaded: uploaded,
			Size: uploaded, RawBytes: sum.Processed, Duration: time.Since(start), Manifest: b.man}, nil
	}
	if sess != nil {
		sess.rotated = time.Now()
	}

	stKeep.Begin("")
	if warmID != "" {
		if err := repo.Forget(ctx, warmID); err != nil {
			pr.Warn("the first-pass snapshot %s could not be removed: %v", shortID(warmID), err)
		}
	}
	removed, kerr := repo.Rotate(ctx, job, b.req.Mode, rj.Keep)
	if kerr != nil {
		pr.Warn("cleaning older snapshots: %v", kerr)
	}
	if rj.Keep.Any() {
		stKeep.Finish(fmt.Sprintf("%d removed, keeping %s", removed, rj.Keep))
	} else {
		stKeep.Finish("all snapshots are kept")
	}
	return &BackupResult{Path: path, Repo: path, Snapshot: sum.SnapshotID, Uploaded: uploaded, Removed: removed,
		Size: uploaded, RawBytes: sum.Processed, Duration: time.Since(start), Manifest: b.man}, nil
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

// imageIDs is the identity of the images behind refs ("" when unknown).
func imageIDs(ctx context.Context, refs []string) string {
	out, err := run.Output(ctx, "docker", append([]string{"image", "inspect", "--format", "{{.Id}}"}, refs...)...)
	if err != nil {
		return ""
	}
	return strings.Join(strings.Fields(string(out)), " ")
}

// pruneStage removes dump and image files of a live stage that no longer
// belong to the backup (a database or an app was deleted).
func pruneStage(stage string, keep map[string]bool) {
	for _, sub := range []string{prefixDumps} {
		es, err := os.ReadDir(filepath.Join(stage, sub))
		if err != nil {
			continue
		}
		for _, e := range es {
			if rel := sub + "/" + e.Name(); !keep[rel] {
				_ = os.Remove(filepath.Join(stage, sub, e.Name()))
			}
		}
	}
}

// writeStage creates a file under the stage directory and fills it.
func writeStage(stage, rel string, fill func(*os.File) error) error {
	p := filepath.Join(stage, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(p+".new", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := fill(f); err != nil {
		f.Close()
		os.Remove(p + ".new")
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(p+".new", p)
}

// backupPathsFrom is backupPaths with the snapshot to compare against (the
// files unchanged since then are not read again).
func (r *Repo) backupPathsFrom(ctx context.Context, parent string, paths, excludes, tags []string, st *Step, warn func(string, ...any), extra ...string) (resticSummary, error) {
	if parent != "" {
		extra = append([]string{"--parent", parent}, extra...)
	}
	return r.backupPaths(ctx, paths, excludes, tags, st, warn, extra...)
}

// writeIfChanged leaves a file with the same content untouched, so the
// repository sees it as unchanged.
func writeIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && string(old) == string(data) {
		return nil
	}
	return os.WriteFile(path, data, 0o600)
}

const (
	liveRecordsEvery = 5 * time.Minute  // Coolify's own records are read again this often
	liveRotateEvery  = 10 * time.Minute // older live snapshots are thinned this often
	livePlanEvery    = 10 * time.Minute // what there is to back up is looked up again this often
)

// LiveSession is what the live service remembers between its runs: the
// plan (so a run does not look everything up again) and when the records
// and the retention were last done.
type LiveSession struct {
	b         *backupper
	sig       string
	planned   time.Time
	records   []string
	recordsAt time.Time
	rotated   time.Time
	images    map[string]string // images known to be in the repository
}

// containerSig changes when a container is created, removed or restarted.
func containerSig(ctx context.Context) string {
	out, err := run.Text(ctx, "docker", "ps", "--no-trunc", "--format", "{{.ID}} {{.Names}} {{.CreatedAt}}")
	if err != nil {
		return ""
	}
	var keep []string
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.Contains(l, " cm-wal-") {
			keep = append(keep, l)
		}
	}
	sort.Strings(keep)
	return strings.Join(keep, "\n")
}

// Run makes one live backup. The plan of the last run is used again while
// the same containers run and it is not older than a few minutes.
func (s *LiveSession) Run(ctx context.Context, in *coolify.Instance, req BackupRequest, pr *Progress) (res *BackupResult, err error) {
	defer func() {
		if err != nil {
			s.b, s.images = nil, nil // look everything up again next time
		}
		pr.End(err)
	}()
	unlock, err := Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	start := time.Now()
	sig := containerSig(ctx)
	if s.b == nil || sig == "" || sig != s.sig || time.Since(s.planned) > livePlanEvery || s.b.in.Version != in.Version {
		b, err := newPlan(ctx, in, req, pr)
		if err != nil {
			return nil, err
		}
		s.b, s.sig, s.planned, s.records = b, sig, time.Now(), nil
	} else {
		s.b.pr, s.b.in = pr, in
		s.b.req.Repo = req.Repo
	}
	s.b.req.Repo.session = s
	return s.b.toRepo(ctx, start)
}
