package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/huh"

	"github.com/mtalavi/coolify-mirror/internal/coolify"
	"github.com/mtalavi/coolify-mirror/internal/engine"
)

// askDestination makes sure a recovery key and rclone are there, then asks
// where the backups go and returns the destination (an rclone path or a
// folder that exists).
func askDestination(ctx context.Context, in *coolify.Instance, folder string) (string, error) {
	cfg, err := engine.LoadConfig()
	if err != nil {
		return "", err
	}
	if len(cfg.RecoveryKeys) == 0 {
		fmt.Println(sWarn.Render("  First the recovery key: without it these backups could not be opened after losing this server."))
		if err := createRecoveryKey(ctx, in); err != nil {
			return "", err
		}
	}
	if !engine.RcloneInstalled() {
		if ok, err := withSpinner(ctx, "Installing rclone (free software, checksum verified)", engine.EnsureRclone); err != nil {
			fmt.Println(sMuted.Render("  " + err.Error()))
		} else if ok {
			fmt.Println(sOK.Render("  ✓ ") + "rclone installed")
		}
	}
	var opts []huh.Option[string]
	remotes, _ := engine.RcloneRemotes(ctx)
	for _, r := range remotes {
		opts = append(opts, huh.NewOption("rclone "+r+"  (a folder in it)", r))
	}
	opts = append(opts, huh.NewOption("A folder on this server (another disk or a mount)", "/"))
	if len(remotes) == 0 {
		fmt.Println(sMuted.Render("  rclone has no destination yet: for Google Drive, S3, SFTP… run `rclone config` in another window, then come back."))
	}
	dest := opts[0].Value
	if err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title("Where the backups go").Options(opts...).Value(&dest),
	)).WithTheme(theme()).WithKeyMap(keys()).RunWithContext(ctx); err != nil {
		return "", err
	}
	if dest == "/" {
		folder = "/mnt/backups/" + folder
	}
	if err := huh.NewForm(huh.NewGroup(
		huh.NewInput().Title(map[bool]string{true: "Folder on this server", false: "Folder in " + dest}[dest == "/"]).Value(&folder),
	)).WithTheme(theme()).WithKeyMap(keys()).RunWithContext(ctx); err != nil {
		return "", err
	}
	target := strings.TrimSpace(folder)
	if dest != "/" {
		return dest + strings.TrimLeft(target, "/"), nil
	}
	if !filepath.IsAbs(target) {
		return "", fmt.Errorf("%q: give the full path of the folder, like /mnt/backups/coolify", target)
	}
	return target, os.MkdirAll(target, 0o700)
}

// incrementalWizard schedules small frequent backups into a repository:
// only what changed since the last one is uploaded.
func incrementalWizard(ctx context.Context, in *coolify.Instance, what []string, name, folder string) error {
	fmt.Println(boxed(sBox, sTitle.Render("Incremental backup")+"\n"+
		"A repository at the destination: every backup uploads only what changed since the\n"+
		"last one, so it can run all day. Each one still restores on its own.\n"+
		sMuted.Render("Kept: the newest 24, then one per day (7), per week (4), per month (6).")))
	target, err := askDestination(ctx, in, folder)
	if err != nil {
		return err
	}
	every := "15min"
	if err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title("How often").Options(
			huh.NewOption("Every 15 minutes", "15min"),
			huh.NewOption("Every 30 minutes", "30min"),
			huh.NewOption("Every hour", "1h"),
			huh.NewOption("Every 6 hours", "6h"),
		).Value(&every),
		huh.NewInput().Title("Name of this schedule").Value(&name),
	)).WithTheme(theme()).WithKeyMap(keys()).RunWithContext(ctx); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	args := append(append([]string{}, what...), "--incremental", "--to", target)
	cal, err := withSpinner(ctx, "Writing the timer", func(ctx context.Context) (string, error) {
		return engine.AddSchedule(ctx, name, every, args)
	})
	if err != nil {
		return err
	}
	fmt.Println(sOK.Render("  ✓ ") + fmt.Sprintf("Scheduled %q (%s) → %s", name, cal, target))
	if err := engine.RunScheduleNow(ctx, name); err != nil {
		return err
	}
	fmt.Println(sOK.Render("  ✓ ") + "The first one runs now in the background (it uploads everything). Result: " + autoMenuName + " · journalctl -fu coolify-mirror-" + name)
	return nil
}

// liveWizard starts the live backup service.
func liveWizard(ctx context.Context, in *coolify.Instance, what []string, name, folder string) error {
	fmt.Println(boxed(sBox, sTitle.Render("Live backup")+"\n"+
		"A small service uploads what changed in the volumes and databases, again and again:\n"+
		"every 15 seconds to a disk, SFTP or S3, every 2 minutes to Google Drive and other\n"+
		"cloud drives (they limit requests). No container is ever paused.\n"+
		sMuted.Render("After losing the server, the newest state at the destination restores on a new one.")))
	target, err := askDestination(ctx, in, folder)
	if err != nil {
		return err
	}
	wal := false
	if err := huh.NewForm(huh.NewGroup(
		huh.NewConfirm().Title("Follow PostgreSQL databases by their change log?").
			Description("Off: a database that changed is dumped again on each run (simple, fine for small ones).\n"+
				"On: a helper container receives every change as it is written; nothing in the database\n"+
				"is changed and it is not restarted. Best for large or busy databases.").
			Affirmative("On").Negative("Off").Value(&wal),
		huh.NewInput().Title("Name of this live backup").Value(&name),
	)).WithTheme(theme()).WithKeyMap(keys()).RunWithContext(ctx); err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	cfg := engine.LiveConfig{Name: name, Dest: target, Args: append(append([]string{}, what...), "--to", target), Keep: engine.DefaultLiveKeep}
	if wal {
		cfg.WAL = "all"
	}
	every, class := engine.LiveInterval(ctx, &cfg)
	if _, err := withSpinner(ctx, "Starting the service", func(ctx context.Context) (bool, error) {
		return true, engine.AddLive(ctx, cfg)
	}); err != nil {
		return err
	}
	fmt.Println(sOK.Render("  ✓ ") + fmt.Sprintf("Live backup %q runs: every %s (%s destination) → %s", name, every, class, target))
	st, err := withSpinner(ctx, "Its first run uploads everything", func(ctx context.Context) (engine.LiveStatus, error) {
		deadline := time.Now().Add(15 * time.Minute)
		for time.Now().Before(deadline) {
			st := engine.ReadLiveStatus(ctx, name)
			if !st.LastOK.IsZero() {
				return st, nil
			}
			if st.Error != "" {
				return st, errors.New(st.Error)
			}
			select {
			case <-ctx.Done():
				return st, ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		return engine.LiveStatus{}, errors.New("still running; see: coolify-mirror live status")
	})
	if err != nil {
		return fmt.Errorf("the first run: %w (the service keeps trying: coolify-mirror live status)", err)
	}
	fmt.Println(sOK.Render("  ✓ ") + fmt.Sprintf("First run done: %s uploaded in %s. Status any time: sudo coolify-mirror live status", engine.HumanBytes(st.Uploaded), st.Took))
	return nil
}
