package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/archive"
	"github.com/mtalavi/coolify-mirror/internal/docker"
	"github.com/mtalavi/coolify-mirror/internal/run"
)

// An incremental destination is a repository: every backup uploads only the
// data that changed since the last one, and each one still restores on its
// own. The repository is kept by restic (free software, BSD-2): encrypted,
// deduplicated, checked. Its password is random; a copy encrypted to the
// recovery keys lies next to the repository, so the recovery key opens
// everything on any server.
//
//	DEST/<host>.cmrepo/      the repository
//	DEST/<host>.cmrepo.key   its password, encrypted to the recovery keys

const (
	repoSuffix    = ".cmrepo"
	repoKeySuffix = ".cmrepo.key"
	tagBackup     = "cm"       // a finished backup
	tagWarm       = "cm-warm"  // the first pass of a backup, before the containers pause
	tagImage      = "cm-image" // docker images kept for backups, stored once and shared by them
	tagImageKey   = "img-"     // + key: on the image's snapshot and on every backup that needs it
)

// StageDir holds the small parts of an incremental backup (records, dumps,
// kept images) while the repository reads them; always the same path, so
// the repository sees the same files change from run to run.
var StageDir = filepath.Join(HomeDir, "stage")

// reposDir keeps the repository passwords of this server (root only).
func reposDir() string { return filepath.Join(HomeDir, "repos") }

// Repo is an opened repository.
type Repo struct {
	Dest string // what the user named: an rclone path or a folder
	Host string
	URL  string // restic's name of the repository
	pass string
}

// RepoPath is where the repository of a host lies in a destination.
func RepoPath(dest, host string) string { return joinDest(dest, safeName(host)+repoSuffix) }

func repoURL(path string) string {
	if IsRemote(path) {
		return "rclone:" + path
	}
	return path
}

func repoPassFile(path string) string {
	sum := sha256.Sum256([]byte(path))
	return filepath.Join(reposDir(), hex.EncodeToString(sum[:8])+".json")
}

type repoSecret struct {
	Path     string   `json:"path"`
	Password string   `json:"password"`
	SealedTo []string `json:"sealed_to"` // recovery keys the copy at the destination is encrypted to
}

// restic runs the repository program; out receives its standard output.
func (r *Repo) restic(ctx context.Context, out io.Writer, args ...string) ([]byte, error) {
	return r.resticIn(ctx, nil, out, args...)
}

// resticIn is restic with something to read on its standard input.
func (r *Repo) resticIn(ctx context.Context, in io.Reader, out io.Writer, args ...string) ([]byte, error) {
	cache := filepath.Join(HomeDir, "cache", "restic")
	_ = os.MkdirAll(cache, 0o700)
	return run.Do(ctx, run.Spec{Name: "restic", Args: args, Stdin: in, Stdout: out, Env: []string{
		"RESTIC_REPOSITORY=" + r.URL, "RESTIC_PASSWORD=" + r.pass, "RESTIC_CACHE_DIR=" + cache,
		"RESTIC_PROGRESS_FPS=0.5",
	}})
}

// readDest reads a small file of a destination (nil when it is not there).
func readDest(ctx context.Context, path string) ([]byte, error) {
	if !IsRemote(path) {
		b, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return b, err
	}
	dir, name := parentOf(path), path[strings.LastIndexAny(path, "/:")+1:]
	out, err := run.Output(ctx, "rclone", "lsf", "--files-only", "--include", "/"+name, dir)
	if err != nil {
		if strings.Contains(err.Error(), "directory not found") {
			return nil, nil
		}
		return nil, err
	}
	if strings.TrimSpace(string(out)) == "" {
		return nil, nil
	}
	return run.Output(ctx, "rclone", "cat", path)
}

// writeDest writes a small file to a destination.
func writeDest(ctx context.Context, path string, data []byte) error {
	if !IsRemote(path) {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o600)
	}
	_, err := run.Do(ctx, run.Spec{Name: "rclone", Args: []string{"rcat", path}, Stdin: bytes.NewReader(data)})
	return err
}

func sameKeys(a, b []string) bool {
	x, y := append([]string{}, a...), append([]string{}, b...)
	sort.Strings(x)
	sort.Strings(y)
	return strings.Join(x, ",") == strings.Join(y, ",")
}

// OpenRepoForBackup opens the repository of this server in dest, creating it
// on the first run, and keeps the sealed copy of its password current.
func OpenRepoForBackup(ctx context.Context, dest, host string) (*Repo, error) {
	cfg, err := LoadConfig()
	if err != nil {
		return nil, err
	}
	if len(cfg.RecoveryKeys) == 0 {
		return nil, errors.New("no recovery key yet: without it the repository could not be opened after losing the server - create one first: sudo coolify-mirror recovery-key create")
	}
	if _, err := EnsureRestic(ctx); err != nil {
		return nil, err
	}
	if IsRemote(dest) {
		if err := checkRemote(ctx, dest); err != nil {
			return nil, err
		}
	}
	path := RepoPath(dest, host)
	r := &Repo{Dest: dest, Host: host, URL: repoURL(path)}
	keyAt := joinDest(dest, safeName(host)+repoKeySuffix)
	var sec repoSecret
	if b, err := os.ReadFile(repoPassFile(path)); err == nil && json.Unmarshal(b, &sec) == nil && sec.Password != "" {
		r.pass = sec.Password
	} else {
		sealed, err := readDest(ctx, keyAt)
		if err != nil {
			return nil, fmt.Errorf("the destination %s does not work: %w", dest, err)
		}
		if sealed != nil {
			return nil, fmt.Errorf("%s already holds the repository of a server named %s, and this server does not have its password - restore it here first (coolify-mirror restore %s --recovery-key …) or choose another folder", dest, host, dest)
		}
		pw := make([]byte, 32)
		if _, err := rand.Read(pw); err != nil {
			return nil, err
		}
		r.pass = hex.EncodeToString(pw)
		// The password is saved here and sealed at the destination before the
		// repository exists: a repository never lies there without its key.
		sec = repoSecret{Path: path, Password: r.pass}
		if err := saveRepoSecret(path, sec); err != nil {
			return nil, err
		}
	}
	if !sameKeys(sec.SealedTo, cfg.RecoveryKeys) {
		sealed, err := archive.SealFor([]byte(r.pass), cfg.RecoveryKeys)
		if err != nil {
			return nil, err
		}
		if err := writeDest(ctx, keyAt, sealed); err != nil {
			return nil, fmt.Errorf("write the repository key to %s: %w", keyAt, err)
		}
		sec.SealedTo = cfg.RecoveryKeys
		if err := saveRepoSecret(path, sec); err != nil {
			return nil, err
		}
	}
	// A live backup opens the same repository every few seconds: look at it
	// once per process.
	if openedRepos[path] {
		return r, nil
	}
	if _, err := r.restic(ctx, nil, "cat", "config", "--no-lock"); err != nil {
		if _, ierr := r.restic(ctx, nil, "init"); ierr != nil {
			return nil, fmt.Errorf("create the repository in %s: %w", dest, ierr)
		}
	}
	// A run that was killed leaves its lock behind: remove stale ones only.
	_, _ = r.restic(ctx, nil, "unlock")
	openedRepos[path] = true
	return r, nil
}

var openedRepos = map[string]bool{}

func saveRepoSecret(path string, s repoSecret) error {
	if err := os.MkdirAll(reposDir(), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(repoPassFile(path), b, 0o600)
}

// RepoAt describes a repository found in a restore source.
type RepoAt struct {
	Path string // DEST/<host>.cmrepo
	Host string
}

// FindRepos lists the repositories of a destination. A source that names
// one repository (…/<host>.cmrepo) gives just that one.
func FindRepos(ctx context.Context, src string) ([]RepoAt, error) {
	src = strings.TrimRight(strings.TrimSpace(src), "/")
	if strings.HasSuffix(src, repoSuffix) {
		base := src[strings.LastIndexAny(src, "/:")+1:]
		return []RepoAt{{Path: src, Host: strings.TrimSuffix(base, repoSuffix)}}, nil
	}
	var names []string
	if IsRemote(src) {
		if err := checkRemote(ctx, src); err != nil {
			return nil, err
		}
		out, err := run.Output(ctx, "rclone", "lsf", "--files-only", "--include", "/*"+repoKeySuffix, src)
		if err != nil {
			if strings.Contains(err.Error(), "directory not found") {
				return nil, nil
			}
			return nil, err
		}
		names = strings.Fields(string(out))
	} else {
		es, err := os.ReadDir(src)
		if err != nil {
			return nil, nil
		}
		for _, e := range es {
			if e.Type().IsRegular() && strings.HasSuffix(e.Name(), repoKeySuffix) {
				names = append(names, e.Name())
			}
		}
	}
	var out []RepoAt
	for _, n := range names {
		host := strings.TrimSuffix(n, repoKeySuffix)
		out = append(out, RepoAt{Path: joinDest(src, host+repoSuffix), Host: host})
	}
	return out, nil
}

// OpenRepoForRestore opens a repository with the recovery key (or with the
// password this server already has).
func OpenRepoForRestore(ctx context.Context, at RepoAt, recoveryKey string) (*Repo, error) {
	if _, err := EnsureRestic(ctx); err != nil {
		return nil, err
	}
	r := &Repo{Dest: parentOf(at.Path), Host: at.Host, URL: repoURL(at.Path)}
	var sec repoSecret
	if b, err := os.ReadFile(repoPassFile(at.Path)); err == nil && json.Unmarshal(b, &sec) == nil && sec.Password != "" {
		r.pass = sec.Password
		return r, nil
	}
	if !strings.HasPrefix(strings.TrimSpace(recoveryKey), archive.IdentityPrefix) {
		return nil, errors.New("this is an incremental repository: it opens with the recovery key (--recovery-key AGE-SECRET-KEY-1…)")
	}
	sealed, err := readDest(ctx, at.Path+".key")
	if err != nil {
		return nil, err
	}
	if sealed == nil {
		return nil, fmt.Errorf("%s.key is missing: the repository cannot be opened without it", at.Path)
	}
	pw, err := archive.OpenSealed(sealed, recoveryKey)
	if err != nil {
		return nil, errors.New("the recovery key does not open this repository")
	}
	r.pass = strings.TrimSpace(string(pw))
	return r, nil
}

// Snapshot is one backup in a repository.
type Snapshot struct {
	ID      string    `json:"id"`
	ShortID string    `json:"short_id"`
	Time    time.Time `json:"time"`
	Host    string    `json:"hostname"`
	Tags    []string  `json:"tags"`
	Paths   []string  `json:"paths"`
}

// Has reports whether the snapshot carries a tag.
func (s Snapshot) Has(tag string) bool {
	for _, t := range s.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

// Job is the schedule (or "manual") that made the snapshot.
func (s Snapshot) Job() string {
	for _, t := range s.Tags {
		if strings.HasPrefix(t, "job-") {
			return strings.TrimPrefix(t, "job-")
		}
	}
	return ""
}

// Mode is "full" or "selective".
func (s Snapshot) Mode() string {
	if s.Has(ModeFull) {
		return ModeFull
	}
	return ModeSelective
}

// Snapshots lists the finished backups of a repository, newest first.
func (r *Repo) Snapshots(ctx context.Context) ([]Snapshot, error) {
	out, err := r.restic(ctx, nil, "snapshots", "--json", "--tag", tagBackup, "--no-lock")
	if err != nil {
		return nil, err
	}
	var list []Snapshot
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("unexpected answer of the repository: %w", err)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Time.After(list[j].Time) })
	return list, nil
}

// resticSummary is the last line of `restic backup --json`.
type resticSummary struct {
	Type       string `json:"message_type"`
	Added      int64  `json:"data_added"`
	Packed     int64  `json:"data_added_packed"`
	Processed  int64  `json:"total_bytes_processed"`
	Files      int64  `json:"total_files_processed"`
	SnapshotID string `json:"snapshot_id"`
	// status lines
	BytesDone  int64 `json:"bytes_done"`
	TotalBytes int64 `json:"total_bytes"`
	// restore
	BytesRestored int64 `json:"bytes_restored"`
}

// jsonLines feeds each JSON line restic prints to fn.
type jsonLines struct {
	buf bytes.Buffer
	fn  func(resticSummary)
}

func (j *jsonLines) Write(p []byte) (int, error) {
	j.buf.Write(p)
	for {
		line, err := j.buf.ReadBytes('\n')
		if err != nil {
			j.buf.Write(line) // incomplete: wait for the rest
			break
		}
		var s resticSummary
		if json.Unmarshal(bytes.TrimSpace(line), &s) == nil && s.Type != "" {
			j.fn(s)
		}
	}
	return len(p), nil
}

// backupPaths saves paths as one snapshot and returns what it added.
// Unreadable files (exit 3) are a warning, not a failure.
func (r *Repo) backupPaths(ctx context.Context, paths, excludes, tags []string, st *Step, warn func(string, ...any), extra ...string) (resticSummary, error) {
	args := []string{"backup", "--json", "--host", r.Host, "--group-by", "host,tags", "--tag", strings.Join(tags, ",")}
	args = append(args, extra...)
	for _, e := range excludes {
		args = append(args, "--exclude", e)
	}
	args = append(args, paths...)
	var sum resticSummary
	var last int64
	w := &jsonLines{fn: func(s resticSummary) {
		switch s.Type {
		case "status":
			if st != nil {
				if s.TotalBytes > 0 {
					st.SetWeight(s.TotalBytes)
				}
				st.Advance(s.BytesDone - last)
				last = s.BytesDone
			}
		case "summary":
			sum = s
		}
	}}
	_, err := r.restic(ctx, w, args...)
	if err != nil && sum.SnapshotID != "" {
		var re *run.Error
		if errors.As(err, &re) && re.Code == 3 {
			warn("some files could not be read and are not in this backup: %s", firstLine(re.Error()))
			err = nil
		}
	}
	skippable := false
	for _, e := range extra {
		skippable = skippable || e == "--skip-if-unchanged"
	}
	if err == nil && sum.SnapshotID == "" && !(skippable && sum.Type == "summary") {
		err = errors.New("the repository reported no snapshot")
	}
	return sum, err
}

// Forget removes snapshots by id.
func (r *Repo) Forget(ctx context.Context, ids ...string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := r.restic(ctx, nil, append([]string{"forget"}, ids...)...)
	return err
}

// Rotate keeps the snapshots of one job that the retention names, deletes
// the others and frees their space. It returns how many were removed.
func (r *Repo) Rotate(ctx context.Context, job, mode string, keep Retention) (int, error) {
	if !keep.Any() {
		return 0, nil
	}
	// Grouped by host only: the backups of a job carry the keys of their
	// images as tags, and must still count as one series.
	args := []string{"forget", "--json", "--host", r.Host, "--tag", strings.Join([]string{tagBackup, mode, "job-" + job}, ","), "--group-by", "host"}
	add := func(flag string, n int) {
		if n > 0 {
			args = append(args, flag, fmt.Sprint(n))
		}
	}
	add("--keep-last", keep.Last)
	add("--keep-hourly", keep.Hourly)
	add("--keep-daily", keep.Daily)
	add("--keep-weekly", keep.Weekly)
	add("--keep-monthly", keep.Monthly)
	out, err := r.restic(ctx, nil, args...)
	if err != nil {
		return 0, err
	}
	var groups []struct {
		Remove []json.RawMessage `json:"remove"`
	}
	_ = json.Unmarshal(out, &groups)
	n := 0
	for _, g := range groups {
		n += len(g.Remove)
	}
	if n > 0 {
		r.cleanImages(ctx)
	}
	// Freeing the space rewrites packs at the destination: once a day is
	// enough, however often the backup runs.
	mark := repoPassFile(strings.TrimPrefix(r.URL, "rclone:")) + ".pruned"
	if fi, err := os.Stat(mark); n == 0 || (err == nil && time.Since(fi.ModTime()) < 24*time.Hour) {
		return n, nil
	}
	if _, err := r.restic(ctx, nil, "prune"); err != nil {
		return n, fmt.Errorf("free the space of removed snapshots: %w", err)
	}
	_ = os.WriteFile(mark, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o600)
	return n, nil
}

// repoIndex is stage/repo.json: where each part of the backup lies, so a
// restored snapshot can be put together as a normal backup file again.
type repoIndex struct {
	Format  string     `json:"format"`
	Records []string   `json:"records"` // the small entries, in the order of a backup file
	Trees   []repoTree `json:"trees"`
	Dumps   []repoFile `json:"dumps,omitempty"`
	Images  []repoFile `json:"images,omitempty"`
}

type repoTree struct {
	Prefix string `json:"prefix"` // entry prefix in a backup file ("volumes/<name>", "paths/<path>")
	Root   string `json:"root"`   // the directory or file on the server
	Skip   string `json:"skip,omitempty"`
}

type repoFile struct {
	Entry string `json:"entry"`           // entry name (dumps) or prefix (images) in a backup file
	File  string `json:"file,omitempty"`  // under the stage directory
	Image string `json:"image,omitempty"` // images: the key of the snapshot that holds the image
	Size  int64  `json:"size"`
}

const repoIndexName = "repo.json"

// readLines returns the non-empty lines of b.
func readLines(b []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// CheckRepo verifies the structure of a repository (every index, pack list
// and snapshot); it reads no pack contents, so it is cheap on slow remotes.
func CheckRepo(ctx context.Context, at RepoAt, recoveryKey string) error {
	r, err := OpenRepoForRestore(ctx, at, recoveryKey)
	if err != nil {
		return err
	}
	if _, err := r.restic(ctx, nil, "check"); err != nil {
		return fmt.Errorf("the repository %s has a fault: %w", at.Path, err)
	}
	return nil
}

// CheckRepoIfDue checks the repository once a week after a backup. It
// returns a line to print ("! …" for a fault), or nothing.
func CheckRepoIfDue(ctx context.Context, dest, host string) string {
	path := RepoPath(dest, host)
	mark := repoPassFile(path) + ".checked"
	if fi, err := os.Stat(mark); err == nil && time.Since(fi.ModTime()) < 7*24*time.Hour {
		return ""
	}
	if err := CheckRepo(ctx, RepoAt{Path: path, Host: safeName(host)}, ""); err != nil {
		return "! " + err.Error()
	}
	_ = os.WriteFile(mark, []byte(time.Now().Format(time.RFC3339)+"\n"), 0o600)
	return "Weekly check of the repository: sound."
}

// Docker images a backup keeps are large and change rarely. They are not
// staged on disk: `docker save` is streamed into the repository once, as a
// snapshot of its own, and every backup that needs the image names it by
// its key. An image leaves the repository when no backup names it any more.

// imageKey identifies a group of images by their names and contents.
func imageKey(refs []string, ids string) string {
	s := append([]string{}, refs...)
	sort.Strings(s)
	sum := sha256.Sum256([]byte(strings.Join(s, "\n") + "\n" + ids))
	return hex.EncodeToString(sum[:8])
}

// keysOf returns the image keys a snapshot carries.
func keysOf(s Snapshot) []string {
	var out []string
	for _, t := range s.Tags {
		if k, ok := strings.CutPrefix(t, tagImageKey); ok {
			out = append(out, k)
		}
	}
	return out
}

// imageSnapshots lists the images in the repository: key -> snapshot id.
func (r *Repo) imageSnapshots(ctx context.Context) (map[string]string, error) {
	out, err := r.restic(ctx, nil, "snapshots", "--json", "--tag", tagImage, "--no-lock")
	if err != nil {
		return nil, err
	}
	var list []Snapshot
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("unexpected answer of the repository: %w", err)
	}
	m := map[string]string{}
	for _, s := range list {
		for _, k := range keysOf(s) {
			m[k] = s.ID
		}
	}
	return m, nil
}

// saveImage streams `docker save` of refs into the repository.
func (r *Repo) saveImage(ctx context.Context, key string, refs []string, st *Step) (id string, packed int64, err error) {
	pr, pw := io.Pipe()
	errc := make(chan error, 1)
	go func() {
		err := docker.Save(ctx, refs, pw)
		pw.CloseWithError(err)
		errc <- err
	}()
	var sum resticSummary
	var last int64
	w := &jsonLines{fn: func(s resticSummary) {
		switch s.Type {
		case "status":
			if st != nil {
				st.Advance(s.BytesDone - last)
				last = s.BytesDone
			}
		case "summary":
			sum = s
		}
	}}
	_, err = r.resticIn(ctx, pr, w, "backup", "--json", "--host", r.Host, "--stdin", "--stdin-filename", key+".tar",
		"--tag", tagImage+","+tagImageKey+key)
	pr.CloseWithError(err)
	if serr := <-errc; serr != nil {
		return "", 0, fmt.Errorf("docker save: %w", serr)
	}
	if err == nil && sum.SnapshotID == "" {
		err = errors.New("the repository reported no snapshot")
	}
	return sum.SnapshotID, sum.Packed, err
}

// dumpImage writes the `docker save` stream of an image key to w.
func (r *Repo) dumpImage(ctx context.Context, key string, w io.Writer) error {
	imgs, err := r.imageSnapshots(ctx)
	if err != nil {
		return err
	}
	id, ok := imgs[key]
	if !ok {
		return fmt.Errorf("the repository no longer holds the image %s", key)
	}
	_, err = r.restic(ctx, w, "dump", "--no-lock", id, "/"+key+".tar")
	return err
}

// cleanImages forgets the images no backup names any more. An image stored
// in the last day stays: the backup that names it may still be running.
func (r *Repo) cleanImages(ctx context.Context) {
	out, err := r.restic(ctx, nil, "snapshots", "--json", "--tag", tagImage, "--no-lock")
	if err != nil {
		return
	}
	var imgs []Snapshot
	if json.Unmarshal(out, &imgs) != nil || len(imgs) == 0 {
		return
	}
	snaps, err := r.Snapshots(ctx)
	if err != nil {
		return
	}
	used := map[string]bool{}
	for _, s := range snaps {
		for _, k := range keysOf(s) {
			used[k] = true
		}
	}
	var ids []string
	for _, im := range imgs {
		named := false
		for _, k := range keysOf(im) {
			named = named || used[k]
		}
		if !named && time.Since(im.Time) > 24*time.Hour {
			ids = append(ids, im.ID)
		}
	}
	_ = r.Forget(ctx, ids...)
}
