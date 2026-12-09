package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mtalavi/coolify-mirror/internal/archive"
)

// IsRepoSource reports whether a restore source names a repository itself
// (…/<host>.cmrepo).
func IsRepoSource(s string) bool {
	return strings.HasSuffix(strings.TrimRight(strings.TrimSpace(s), "/"), repoSuffix)
}

// repoFor picks the repository a restore source means: the named one, or
// the only one of the folder. A folder that also holds backup files (.cmb)
// keeps giving its newest file, unless a snapshot was asked for.
func repoFor(ctx context.Context, src, snapshot string) (*RepoAt, error) {
	if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") || strings.HasSuffix(src, ".cmb") {
		return nil, nil
	}
	if !IsRemote(src) {
		if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
			return nil, nil
		}
	}
	repos, err := FindRepos(ctx, src)
	if err != nil || len(repos) == 0 {
		return nil, err
	}
	if !IsRepoSource(src) && snapshot == "" {
		if files, err := ListBackupsAt(ctx, src); err == nil && len(files) > 0 {
			return nil, nil
		}
	}
	if len(repos) > 1 {
		var names []string
		for _, r := range repos {
			names = append(names, r.Path)
		}
		return nil, fmt.Errorf("%s holds the repositories of %d servers - name one of them:\n  %s", src, len(repos), strings.Join(names, "\n  "))
	}
	return &repos[0], nil
}

// ListSnapshotsAt lists the backups of the repository a source names.
func ListSnapshotsAt(ctx context.Context, src, recoveryKey string) ([]Snapshot, *RepoAt, error) {
	src = strings.TrimSpace(src)
	at, err := repoFor(ctx, src, "list")
	if err != nil {
		return nil, nil, err
	}
	if at == nil {
		return nil, nil, fmt.Errorf("no incremental repository in %s", src)
	}
	repo, err := OpenRepoForRestore(ctx, *at, recoveryKey)
	if err != nil {
		return nil, at, err
	}
	list, err := repo.Snapshots(ctx)
	return list, at, err
}

// fetchRepo brings one snapshot of a repository here and puts it together
// as a normal backup file. It returns the file and its key.
func fetchRepo(ctx context.Context, at RepoAt, recoveryKey, snapshot string, pr *Progress) (string, string, error) {
	st := pr.Add("Download from the repository", 0)
	st.Begin(at.Path)
	fail := func(err error) (string, string, error) {
		st.Fail(err)
		return "", "", err
	}
	repo, err := OpenRepoForRestore(ctx, at, recoveryKey)
	if err != nil {
		return fail(err)
	}
	snaps, err := repo.Snapshots(ctx)
	if err != nil {
		if strings.Contains(err.Error(), "wrong password") {
			err = errors.New("the recovery key does not open this repository")
		}
		return fail(err)
	}
	if len(snaps) == 0 {
		return fail(fmt.Errorf("the repository %s has no finished backup", at.Path))
	}
	snap := snaps[0]
	if snapshot != "" {
		found := false
		for _, s := range snaps {
			if strings.HasPrefix(s.ID, snapshot) {
				snap, found = s, true
				break
			}
		}
		if !found {
			return fail(fmt.Errorf("no snapshot %s in %s (see: coolify-mirror snapshots %s)", snapshot, at.Path, at.Path))
		}
	}
	st.SetDetail(fmt.Sprintf("snapshot %s of %s", snap.ShortID, snap.Time.Local().Format("2006-01-02 15:04")))
	if err := os.MkdirAll(IncomingDir, 0o700); err != nil {
		return fail(err)
	}
	work := filepath.Join(IncomingDir, "snapshot-"+snap.ShortID)
	_ = os.RemoveAll(work)
	defer os.RemoveAll(work)
	var last int64
	w := &jsonLines{fn: func(s resticSummary) {
		if s.Type == "status" {
			if s.TotalBytes > 0 {
				st.SetWeight(s.TotalBytes)
			}
			st.Advance(s.BytesRestored - last)
			last = s.BytesRestored
		}
	}}
	if _, err := repo.restic(ctx, w, "restore", snap.ID, "--target", work, "--json"); err != nil {
		return fail(fmt.Errorf("download snapshot %s: %w", snap.ShortID, err))
	}
	st.Finish(fmt.Sprintf("snapshot %s of %s · %s", snap.ShortID, snap.Time.Local().Format("2006-01-02 15:04"), HumanBytes(last)))

	sb := pr.Add("Put the backup together", last)
	sb.Begin("")
	out := filepath.Join(IncomingDir, fmt.Sprintf("snapshot-%s-%s.cmb", safeName(at.Host), snap.ShortID))
	_ = os.Remove(out)
	key, err := assembleSnapshot(ctx, repo, work, out, sb)
	if err != nil {
		_ = os.Remove(out)
		sb.Fail(err)
		return "", "", err
	}
	fi, _ := os.Stat(out)
	sb.Finish(HumanBytes(fi.Size()))
	return out, key, nil
}

// findStage finds the stage directory inside a restored snapshot: the
// usual one, or the one of a live job.
func findStage(work string) (string, error) {
	cands := []string{filepath.Join(work, StageDir)}
	if m, _ := filepath.Glob(filepath.Join(work, LiveDir, "*", "stage")); len(m) > 0 {
		cands = append(cands, m...)
	}
	for _, c := range cands {
		if _, err := os.Stat(filepath.Join(c, repoIndexName)); err == nil {
			return c, nil
		}
	}
	return "", errors.New("the snapshot is incomplete: it has no records")
}

// assembleSnapshot writes the restored files of a snapshot (under work) as
// a backup file: the records first, then the data in the usual layout.
func assembleSnapshot(ctx context.Context, repo *Repo, work, out string, st *Step) (string, error) {
	stage, err := findStage(work)
	if err != nil {
		return "", err
	}
	var idx repoIndex
	ib, err := os.ReadFile(filepath.Join(stage, repoIndexName))
	if err != nil {
		return "", fmt.Errorf("the snapshot is incomplete: %w", err)
	}
	if err := json.Unmarshal(ib, &idx); err != nil {
		return "", fmt.Errorf("%s: %w", repoIndexName, err)
	}
	key := NewPassphrase()
	w, err := archive.Create(out, key)
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			w.Abort()
		}
	}()
	for _, name := range idx.Records {
		f, err := os.Open(filepath.Join(stage, "records", filepath.FromSlash(name)))
		if err != nil {
			return "", fmt.Errorf("the snapshot is incomplete: %w", err)
		}
		fi, _ := f.Stat()
		err = w.AddStream(name, fi.Size(), f, nil)
		f.Close()
		if err != nil {
			return "", err
		}
	}
	for _, t := range idx.Trees {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		root := filepath.Join(work, t.Root)
		if _, err := os.Lstat(root); err != nil {
			continue // it was empty or gone when the backup ran
		}
		if _, err := w.AddTree(t.Prefix, root, archive.TreeOptions{Ctx: ctx, Progress: st.Advance}); err != nil {
			return "", fmt.Errorf("%s: %w", t.Root, err)
		}
	}
	for _, d := range idx.Dumps {
		f, err := os.Open(filepath.Join(stage, filepath.FromSlash(d.File)))
		if err != nil {
			return "", err
		}
		fi, _ := f.Stat()
		err = w.AddStream(d.Entry, fi.Size(), f, st.Advance)
		f.Close()
		if err != nil {
			return "", err
		}
	}
	for _, im := range idx.Images {
		// The image comes straight from the repository into the file.
		pr, pw := io.Pipe()
		errc := make(chan error, 1)
		go func() {
			err := repo.dumpImage(ctx, im.Image, pw)
			pw.CloseWithError(err)
			errc <- err
		}()
		err := w.AddTarStream(im.Entry, pr, st.Advance)
		pr.CloseWithError(err)
		if derr := <-errc; derr != nil {
			return "", fmt.Errorf("image of the backup: %w", derr)
		}
		if err != nil {
			return "", err
		}
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	ok = true
	return key, nil
}

// snapshotMark separates a restore source from the snapshot wanted:
// "gdrive:coolify@1a2b3c4d".
const snapshotMark = "@snapshot="

// WithSnapshot names one snapshot of a source.
func WithSnapshot(src, id string) string {
	if id == "" {
		return src
	}
	return src + snapshotMark + id
}

// SplitSnapshot undoes WithSnapshot.
func SplitSnapshot(src string) (string, string) {
	if i := strings.LastIndex(src, snapshotMark); i >= 0 {
		return src[:i], src[i+len(snapshotMark):]
	}
	return src, ""
}
