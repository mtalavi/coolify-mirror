package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/run"
)

// Live backup: a small service that, every few seconds, uploads what
// changed in the volumes and databases to the incremental repository of a
// destination. Each run is a complete, restorable snapshot; the restore is
// the usual one. It never pauses a container.
//
// How often it runs follows the destination: a storage that takes small
// writes well (a disk, SFTP, S3 and the like) every 15 seconds, a consumer
// cloud drive (Google Drive, Dropbox, OneDrive …) every 2 minutes, because
// those limit the number of requests. A longer interval can be asked for,
// a shorter one than the floor of the destination cannot.

const (
	LiveFastFloor = 15 * time.Second
	LiveSlowFloor = 2 * time.Minute
	liveUnit      = "coolify-mirror-live-"
)

// LiveConfig is one live backup of this server.
type LiveConfig struct {
	Name     string    `json:"name"`
	Dest     string    `json:"dest"`
	Args     []string  `json:"args"`             // what to back up: the scope flags of `backup`
	Interval int       `json:"interval_seconds"` // 0: the floor of the destination
	WAL      string    `json:"wal,omitempty"`    // "", "all" or container names / resource uuids
	Keep     Retention `json:"keep"`
	Created  time.Time `json:"created"`
}

// LiveStatus is what the service last did.
type LiveStatus struct {
	Name     string    `json:"name"`
	Running  bool      `json:"-"`
	LastOK   time.Time `json:"last_ok"`
	LastTry  time.Time `json:"last_try"`
	Snapshot string    `json:"snapshot,omitempty"`
	// LastChange: when a run last found something to upload.
	LastChange time.Time `json:"last_change"`
	Snapshots  int       `json:"snapshots"`
	Uploaded   int64     `json:"uploaded"`       // by the last run
	Total      int64     `json:"uploaded_total"` // since the service started
	Runs       int       `json:"runs"`
	Fails      int       `json:"fails_in_a_row"`
	Error      string    `json:"error,omitempty"`
	Took       string    `json:"took,omitempty"`
	Interval   string    `json:"interval"`
	DestClass  string    `json:"dest_class"`
	Physical   []string  `json:"change_log,omitempty"` // databases followed by their change log
}

func liveConfigPath(name string) string { return filepath.Join(LiveDir, name, "config.json") }

// The status lies outside the job's folder: that folder is part of what
// is backed up, and a file rewritten there on every run would make every
// run look like a change.
func liveStatusPath(name string) string { return filepath.Join(HomeDir, "live-status", name+".json") }

// DefaultLiveKeep: every run of the last hour or so, then thinner with age.
var DefaultLiveKeep = Retention{Last: 30, Hourly: 24, Daily: 7, Weekly: 4}

// fastTypes are rclone backends that take many small writes well.
var fastTypes = map[string]bool{"local": true, "sftp": true, "s3": true, "b2": true, "ftp": true, "smb": true,
	"swift": true, "azureblob": true, "google cloud storage": true, "webdav": true, "storj": true, "oracleobjectstorage": true}

// DestClass says whether a destination is "fast" or "slow" for frequent
// small uploads, looking through wrappers (crypt, alias, chunker …).
func DestClass(ctx context.Context, dest string) string {
	if !IsRemote(dest) {
		return "fast"
	}
	out, err := run.Output(ctx, "rclone", "config", "dump")
	if err != nil {
		return "slow"
	}
	var cfg map[string]map[string]any
	if json.Unmarshal(out, &cfg) != nil {
		return "slow"
	}
	name := strings.SplitN(dest, ":", 2)[0]
	for i := 0; i < 6; i++ {
		r, ok := cfg[name]
		if !ok {
			return "slow"
		}
		typ, _ := r["type"].(string)
		inner, _ := r["remote"].(string)
		switch typ {
		case "crypt", "alias", "chunker", "compress", "hasher", "cache":
			if !strings.Contains(inner, ":") {
				return "fast" // a wrapper around a local folder
			}
			name = strings.SplitN(inner, ":", 2)[0]
			continue
		}
		if fastTypes[typ] {
			return "fast"
		}
		return "slow"
	}
	return "slow"
}

// LiveInterval is how often a live backup of dest runs: what was asked
// for, but never less than the floor of the destination.
func LiveInterval(ctx context.Context, cfg *LiveConfig) (time.Duration, string) {
	class := DestClass(ctx, cfg.Dest)
	floor := LiveSlowFloor
	if class == "fast" {
		floor = LiveFastFloor
	}
	d := time.Duration(cfg.Interval) * time.Second
	if d < floor {
		d = floor
	}
	return d, class
}

// LoadLive reads the settings of a live backup.
func LoadLive(name string) (*LiveConfig, error) {
	b, err := os.ReadFile(liveConfigPath(name))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no live backup named %q (see: coolify-mirror live list)", name)
		}
		return nil, err
	}
	c := &LiveConfig{}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	return c, nil
}

// ListLive lists the live backups of this server.
func ListLive() []LiveConfig {
	es, _ := os.ReadDir(LiveDir)
	var out []LiveConfig
	for _, e := range es {
		if c, err := LoadLive(e.Name()); err == nil {
			out = append(out, *c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// AddLive saves the settings and starts the service.
func AddLive(ctx context.Context, c LiveConfig) error {
	if !scheduleName.MatchString(c.Name) {
		return fmt.Errorf("name %q: use a-z, 0-9 and -", c.Name)
	}
	if !run.Exists("systemctl") {
		return errors.New("this server has no systemd (systemctl): the live backup runs as a service")
	}
	if c.Created.IsZero() {
		c.Created = time.Now()
	}
	if err := os.MkdirAll(filepath.Join(LiveDir, c.Name), 0o700); err != nil {
		return err
	}
	_ = os.Remove(liveStatusPath(c.Name)) // a new start: the old result says nothing about it
	b, _ := json.MarshalIndent(c, "", "  ")
	if err := os.WriteFile(liveConfigPath(c.Name), append(b, '\n'), 0o600); err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil || strings.HasPrefix(bin, "/tmp") {
		bin = "/usr/local/bin/coolify-mirror"
	}
	unit := "# Written by coolify-mirror (live add). Remove with: coolify-mirror live remove " + c.Name + "\n" +
		"[Unit]\nDescription=coolify-mirror live backup " + c.Name + "\n" +
		"After=docker.service network-online.target\nWants=network-online.target\n\n" +
		"[Service]\nType=simple\nNice=10\nIOSchedulingClass=best-effort\nIOSchedulingPriority=7\n" +
		"Environment=HOME=/root\nRestart=always\nRestartSec=20\n" +
		"ExecStart=" + bin + " live run " + c.Name + "\n\n" +
		"[Install]\nWantedBy=multi-user.target\n"
	if err := os.WriteFile(filepath.Join(UnitDir, liveUnit+c.Name+".service"), []byte(unit), 0o644); err != nil {
		return err
	}
	if _, err := run.Text(ctx, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	_, _ = run.Text(ctx, "systemctl", "stop", liveUnit+c.Name+".service")
	_, err = run.Text(ctx, "systemctl", "enable", "--now", liveUnit+c.Name+".service")
	return err
}

// RemoveLive stops the service and removes what it kept on this server
// (the repository at the destination stays).
func RemoveLive(ctx context.Context, name string) error {
	if _, err := LoadLive(name); err != nil {
		return err
	}
	_, _ = run.Text(ctx, "systemctl", "disable", "--now", liveUnit+name+".service")
	_ = os.Remove(filepath.Join(UnitDir, liveUnit+name+".service"))
	_, _ = run.Text(ctx, "systemctl", "daemon-reload")
	RemoveWALHelpers(ctx, name)
	_ = os.Remove(liveStatusPath(name))
	return os.RemoveAll(filepath.Join(LiveDir, name))
}

// SaveLiveStatus records what the service just did.
func SaveLiveStatus(s LiveStatus) {
	b, _ := json.MarshalIndent(s, "", "  ")
	_ = os.MkdirAll(filepath.Dir(liveStatusPath(s.Name)), 0o700)
	tmp := liveStatusPath(s.Name) + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, liveStatusPath(s.Name))
	}
}

// ReadLiveStatus reads the last status and whether the service runs.
func ReadLiveStatus(ctx context.Context, name string) LiveStatus {
	s := LiveStatus{Name: name}
	if b, err := os.ReadFile(liveStatusPath(name)); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	if out, err := run.Text(ctx, "systemctl", "is-active", liveUnit+name+".service"); err == nil && strings.TrimSpace(out) == "active" {
		s.Running = true
	}
	return s
}

// WALOnly turns the --wal value into the set the cover follows (nil: all).
func WALOnly(v string) map[string]bool {
	if v == "" || v == "all" {
		return nil
	}
	m := map[string]bool{}
	for _, x := range strings.Split(v, ",") {
		if x = strings.TrimSpace(x); x != "" {
			m[x] = true
		}
	}
	return m
}

// RestartLive restarts the live backup services (after an update of the
// program) and returns how many there are.
func RestartLive(ctx context.Context) int {
	n := 0
	for _, c := range ListLive() {
		if _, err := run.Text(ctx, "systemctl", "try-restart", liveUnit+c.Name+".service"); err == nil {
			n++
		}
	}
	return n
}
