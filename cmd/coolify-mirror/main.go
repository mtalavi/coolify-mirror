// Command coolify-mirror backs up Coolify resources (or a whole Coolify
// server) into one encrypted file, shares it over HTTP, and restores it on
// another Coolify server as an exact mirror.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/archive"
	"github.com/mtalavi/coolify-mirror/internal/coolify"
	"github.com/mtalavi/coolify-mirror/internal/dbx"
	"github.com/mtalavi/coolify-mirror/internal/engine"
	"github.com/mtalavi/coolify-mirror/internal/run"
	"github.com/mtalavi/coolify-mirror/internal/transfer"
	"github.com/mtalavi/coolify-mirror/internal/ui"

	"golang.org/x/term"
)

func main() {
	os.Exit(realMain(os.Args[1:]))
}

func realMain(args []string) int {
	// SIGHUP (the SSH connection dropped) cancels like Ctrl+C, so paused
	// containers are resumed and a failed restore is rolled back.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	cmd := ""
	if len(args) > 0 {
		cmd = args[0]
		args = args[1:]
	}
	if cmd != "serve-internal" {
		openLog(cmd)
	}
	if cmd != "serve-internal" {
		// Under `curl … | sudo sh` the keyboard may belong to another terminal;
		// prompts and the menu read it from there (see ui.UseForegroundTTY).
		_ = ui.UseForegroundTTY()
	}
	var err error
	switch cmd {
	case "":
		if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
			usage()
			return 2
		}
		err = ui.Run(ctx)
	case "list", "ls":
		err = cmdList(ctx, args)
	case "backup":
		err = cmdBackup(ctx, args)
	case "restore":
		err = cmdRestore(ctx, args)
	case "serve", "share":
		err = cmdServe(ctx, args)
	case "serve-internal":
		err = cmdServeInternal(ctx, args)
	case "recovery-key":
		err = cmdRecoveryKey(ctx, args)
	case "notify":
		err = cmdNotify(ctx, args)
	case "schedule":
		err = cmdSchedule(ctx, args)
	case "snapshots":
		err = cmdSnapshots(ctx, args)
	case "live":
		err = cmdLive(ctx, args)
	case "repair-panel":
		err = cmdRepairPanel(ctx, args)
	case "start-all":
		err = cmdStartAll(ctx)
	case "update":
		err = cmdUpdate(ctx)
	case "files":
		err = cmdFiles(ctx, args)
	case "version", "--version", "-v":
		fmt.Println("coolify-mirror", engine.Version)
		return 0
	case "help", "--help", "-h":
		usage()
		return 0
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		return 2
	}
	if err != nil {
		if errors.Is(err, context.Canceled) {
			fmt.Fprintln(os.Stderr, "\ncancelled")
			return 130
		}
		fmt.Fprintln(os.Stderr, "\nERROR:", err)
		if logPath != "" {
			fmt.Fprintln(os.Stderr, "details:", logPath)
		}
		return 1
	}
	return 0
}

func usage() {
	fmt.Print(`coolify-mirror ` + engine.Version + ` - move Coolify apps between servers (backup & restore)

Installed as a command: run it as root (sudo) on a Coolify server.

Everyday use
  sudo coolify-mirror                       the menu (arrow keys, Enter, Esc = back)
  sudo coolify-mirror backup --project Shop --serve
                                            back up a project and print the command for the other server
  sudo coolify-mirror restore CODE          restore what the other server shares (CODE = HOST/xxxx-xxxx-…)
  sudo coolify-mirror files                 what coolify-mirror keeps here, with sizes
  sudo coolify-mirror update                install the latest release (checksum verified)
  coolify-mirror help                       this help

Automatic off-site backups (back in minutes after losing the server)
  sudo coolify-mirror recovery-key create [--email ADDR] [--telegram CHAT_ID]
                                            the key that opens every backup on any server; shown once,
                                            optionally sent by email/Telegram (never kept here)
  sudo coolify-mirror backup --full --to gdrive:coolify --keep-remote 7 --keep-local 0
                                            back up, upload (rclone remote or a folder), check the copy,
                                            then delete it here; keep the 7 newest there
  sudo coolify-mirror schedule add --at 03:30 --full --to gdrive:coolify --keep-remote 7
                                            the same every day (systemd timer); schedule list|run NAME|remove NAME
  sudo coolify-mirror restore gdrive:coolify --recovery-key AGE-SECRET-KEY-1…
                                            on a new server: the newest backup of that folder, full or apps
  sudo coolify-mirror schedule add --every 15min --full --data --incremental --to gdrive:coolify
                                            small backups all day: only the data, only what changed
  sudo coolify-mirror snapshots gdrive:coolify [--recovery-key KEY] [--check]
                                            the backups of an incremental repository (--check verifies it)

Live backup (what changes is at the destination within seconds)
  sudo coolify-mirror live add --full --to gdrive:coolify-live [--name live] [--interval 2m] [--wal all]
                                            a service that uploads what changed in the volumes and databases,
                                            again and again, never pausing a container; nothing changed = nothing
                                            sent. Every 15 s to a disk, SFTP, S3 and the like, every 2 min to
                                            Google Drive, Dropbox, OneDrive (they limit requests); --interval
                                            may ask for longer, never for less than that floor.
                                            --project/--domain/--uuid/--all pick a part instead of --full.
                                            --wal all (or names): PostgreSQL 12+ is followed by its change log
                                            through a helper container - no dump per run, nothing changed in the
                                            database, no restart. Without it a database that changed is dumped.
  sudo coolify-mirror live status           running? last check, last change uploaded, failures
  sudo coolify-mirror live remove NAME      stop it (the repository at the destination stays)
  sudo coolify-mirror restore gdrive:coolify-live --recovery-key AGE-SECRET-KEY-1…
                                            on a new server: the newest state (--snapshot ID: an older one)
  sudo coolify-mirror notify set --email ADDR --telegram CHAT_ID [--on failure|always|never]
                                            where reports go (Coolify's mail settings / Telegram bot are used);
                                            notify test · notify show · own SMTP: --smtp-host H --smtp-port 587
                                            --smtp-user U --smtp-password P --smtp-from ADDR; own bot: --telegram-token T

Backup
  sudo coolify-mirror list                  the projects, their resources and domains
  sudo coolify-mirror backup [flags]
        --project NAME,…                whole projects: everything in them (name as in Coolify,
                                        name/environment, or a domain of the project)
        --full                          whole Coolify server (instead of selected resources)
        --domain a.com,b.com            back up the resources serving these domains
        --uuid x,y                      back up these resources (uuid)
        --all                           every resource on this server
        --no-deps                       do not add databases the resources depend on
        --consistency pause|stop|live   how running containers are handled (default pause)
        --data                          a data backup: records, secrets, volumes and databases; apps are
                                        rebuilt from Git, images kept only when they cannot be built or pulled again
        --images apps|all|needed|none   which docker images to include (default apps; needed = what --data keeps)
        --include-backups               full mode: include /data/coolify/backups
        --output DIR                    where to write the file (default /data/coolify-mirror/backups)
        --serve                         share the file over HTTPS when done
        --to DEST                       upload to an rclone remote (name:folder) or a folder, check the copy
        --keep-remote N                 with --to: keep the N newest backups there (default 7, 0 = all)
        --keep-hourly N --keep-daily N --keep-weekly N --keep-monthly N
                                        with --to: also keep the newest of each of the last N hours, days, weeks, months
        --keep-local N                  with --to: keep the N newest uploaded backups here (default 0)
        --incremental                   with --to: keep a repository there and upload only what changed
                                        since the last backup (small and fast, fit for every 15 minutes);
                                        every backup still restores on its own. Kept by default: the
                                        newest 24, then one per day (7), per week (4), per month (6)
        --notify failure|always|never   with --to: report this run (default: notify set --on)

Share
  sudo coolify-mirror serve FILE [flags]  share an existing backup file
        --mode direct|proxy             direct HTTPS port (default 8123) or through Coolify's proxy on port 443
        --port 8123  --host IP  --open-firewall  --detach  --ttl 24h

Restore
  sudo coolify-mirror restore CODE [flags]  download, verify and restore a shared backup
                                        (a link or a .cmb file also works)
        --key KEY                       if the link has no #key=... part
        --recovery-key KEY              the recovery key (AGE-SECRET-KEY-1…); --recovery-key-file FILE
                                        CODE can also be an rclone path (gdrive:folder[/file.cmb]), a folder
                                        or an https:// address: a folder gives its newest backup
                                        (a folder shared by several servers asks for the file)
        --snapshot ID                   an incremental repository: this backup instead of the newest
                                        (see: coolify-mirror snapshots DEST)
        --yes                           do not ask for confirmation
        --on-conflict copy|skip         selective restore: resource already exists here
        --team ID                       selective restore: target team (default 0)
        --no-start                      do not start/deploy restored resources
        --verify-redeploy               after starting, rebuild every application Coolify builds
                                        (same commit, no cache) to prove the next deploy works here
        --keep-download                 keep the downloaded file after a successful restore
        --set-domain OLD=NEW            replace a restored domain (repeatable, e.g. a.com=b.com);
                                        without --yes every domain is asked for at the end
        --panel-url keep|source|none|URL
                                        whole-server restore: the address of this Coolify panel
                                        (default keep: the address this server had before)

Maintenance
  sudo coolify-mirror files delete NAME…  delete them to free disk space (NAME as listed)
        --backups                       every backup (made here or downloaded) not in use
        --all                           everything that is not in use
        --yes                           do not ask for confirmation
  sudo coolify-mirror repair-panel [URL]  make this server's Coolify panel answer again after a
                                        whole-server restore: its own IPs (and URL), proxy rebuilt
  sudo coolify-mirror start-all           ask Coolify to start every resource on this server
                                        that has no running container (recovery helper)

Not installed yet:  ` + engine.InstallCommand + `
Guide with a screenshot of every screen: ` + engine.SiteURL + `
Source, releases and issues:            ` + engine.RepoURL + `
`)
}

var logPath string

func openLog(cmd string) {
	if os.Geteuid() != 0 {
		return
	}
	if err := os.MkdirAll(engine.LogsDir, 0o700); err != nil {
		return
	}
	if cmd == "" {
		cmd = "menu"
	}
	logPath = filepath.Join(engine.LogsDir, time.Now().Format("20060102-150405")+"-"+cmd+".log")
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		logPath = ""
		return
	}
	run.SetLog(f)
	archive.SetDebugLog(func(s string) { run.Logf("%s", s) })
	ui.LogPath = logPath
	engine.CurrentLog = logPath
	run.Logf("coolify-mirror %s %s", engine.Version, cmd)
}

func detect(ctx context.Context) (*coolify.Instance, error) {
	in, err := coolify.Detect(ctx)
	if err != nil {
		return nil, err
	}
	if msg := engine.RecoverPaused(ctx); msg != "" {
		fmt.Println("note:", msg)
	}
	return in, nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func cmdUpdate(ctx context.Context) error {
	v, err := engine.SelfUpdate(ctx)
	if err != nil {
		return err
	}
	if v == "" {
		fmt.Println("coolify-mirror", engine.Version, "is the latest release.")
		return nil
	}
	fmt.Printf("Updated coolify-mirror %s -> %s\n", engine.Version, v)
	if n := engine.RestartLive(ctx); n > 0 {
		fmt.Printf("Restarted %d live backup service(s) with the new version.\n", n)
	}
	return nil
}

// --- files -----------------------------------------------------------------------

func cmdFiles(ctx context.Context, args []string) error {
	sub := "list"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		sub, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("files", flag.ContinueOnError)
	yes := fs.Bool("yes", false, "")
	all := fs.Bool("all", false, "")
	backups := fs.Bool("backups", false, "")
	var names []string
	for {
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() == 0 {
			break
		}
		names = append(names, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if os.Geteuid() != 0 {
		return errors.New("run it as root: sudo coolify-mirror files")
	}
	list, err := engine.ListStored(ctx)
	if err != nil {
		return err
	}
	switch sub {
	case "list", "ls":
		free, total := engine.DiskSpace(engine.HomeDir)
		fmt.Printf("coolify-mirror keeps %s on this server (disk: %s free of %s)\n\n",
			engine.HumanBytes(engine.StoredTotal(list)), engine.HumanBytes(free), engine.HumanBytes(total))
		if len(list) == 0 {
			fmt.Println("Nothing - no backups, downloads or safety copies are kept here.")
			return nil
		}
		// The NAME column fits the longest name: names are typed to delete, never cut.
		nameW := 4
		for _, f := range list {
			nameW = max(nameW, len(f.Name))
		}
		fmt.Printf("%-12s %-*s %10s  %-16s  %s\n", "KIND", nameW, "NAME", "SIZE", "DATE", "ABOUT")
		for _, f := range list {
			about := f.About
			if len(f.Shares) > 0 {
				about += "  [shared right now]"
			}
			if f.Busy != "" {
				about += "  [in use: " + f.Busy + "]"
			}
			fmt.Printf("%-12s %-*s %10s  %-16s  %s\n", engine.KindLabel(f.Kind), nameW, f.Name, engine.HumanBytes(f.Size), f.ModTime.Format("2006-01-02 15:04"), about)
		}
		fmt.Println("\nDelete with: coolify-mirror files delete NAME [NAME...]")
		fmt.Println("        or: coolify-mirror files delete --backups   (every backup not in use)")
		fmt.Println("        or: coolify-mirror files delete --all       (everything not in use)")
		return nil
	case "delete", "rm":
	default:
		return fmt.Errorf("unknown files command %q (use: files, files delete NAME...)", sub)
	}
	var todo []engine.StoredFile
	byName := map[string]engine.StoredFile{}
	ready := map[string]bool{}
	for _, f := range engine.ReadyBackups(list) {
		ready[f.Name] = true
	}
	for _, f := range list {
		byName[f.Name] = f
		if (*all || *backups && ready[f.Name]) && f.Busy == "" {
			todo = append(todo, f)
		}
	}
	for _, n := range names {
		f, ok := byName[strings.TrimPrefix(n, engine.BackupsDir+"/")]
		if !ok {
			f, ok = byName[filepath.Base(n)]
		}
		if !ok {
			return fmt.Errorf("%q is not in the list - see: coolify-mirror files", n)
		}
		if f.Busy != "" {
			return fmt.Errorf("%s cannot be deleted now: %s", f.Name, f.Busy)
		}
		// Not already in the list from --all / --backups.
		if !*all && !(*backups && ready[f.Name]) {
			todo = append(todo, f)
		}
	}
	if len(todo) == 0 && *backups && len(names) == 0 {
		return errors.New("no backups to delete here (not in use) - see: coolify-mirror files")
	}
	if len(todo) == 0 {
		return errors.New("nothing to delete: name the files (see: coolify-mirror files), or use --backups or --all")
	}
	for _, f := range todo {
		fmt.Printf("  - %-12s %s (%s)\n", engine.KindLabel(f.Kind), f.Name, engine.HumanBytes(f.Size))
		for _, w := range engine.DeleteWarnings(f) {
			fmt.Println("      !", w)
		}
	}
	if !*yes && !confirm(fmt.Sprintf("Delete %d item(s) and free %s?", len(todo), engine.HumanBytes(engine.StoredTotal(todo)))) {
		return errors.New("aborted - nothing was deleted")
	}
	var freed int64
	failed := 0
	for _, f := range todo {
		if err := engine.DeleteStored(ctx, f); err != nil {
			failed++
			fmt.Printf("  ✗ %s: %v\n", f.Name, err)
			continue
		}
		freed += f.Size
		fmt.Printf("  ✓ deleted %s\n", f.Name)
	}
	free, _ := engine.DiskSpace(engine.HomeDir)
	fmt.Printf("\nFreed %s - %s free now.\n", engine.HumanBytes(freed), engine.HumanBytes(free))
	if failed > 0 {
		return fmt.Errorf("%d item(s) were not deleted", failed)
	}
	return nil
}

// --- list ------------------------------------------------------------------------

func cmdList(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	in, err := detect(ctx)
	if err != nil {
		return err
	}
	rs, err := in.ListResources(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rs, "", "  ")
		fmt.Println(string(b))
		return nil
	}
	projects := coolify.GroupProjects(rs)
	fmt.Printf("Coolify %s on %s - %d project(s), %d resource(s)\n", in.Version, in.Hostname, len(projects), len(rs))
	// Columns as wide as their longest value (capped); longer names are cut and
	// several domains that do not fit show as "first +N" (all of them: --json).
	domainsOf := func(r coolify.Resource) string {
		if len(r.Domains) == 0 {
			return "-"
		}
		hs := make([]string, len(r.Domains))
		for i, d := range r.Domains {
			hs[i] = coolify.ShowHost(d)
		}
		coolify.SortMainFirst(hs)
		if all := strings.Join(hs, ", "); len(hs) == 1 || len([]rune(all)) <= 40 {
			return all
		}
		return fmt.Sprintf("%s +%d", hs[0], len(hs)-1)
	}
	domW, kindW, nameW, statW := 6, 4, 4, 6
	for _, r := range rs {
		domW = max(domW, len([]rune(domainsOf(r))))
		kindW = max(kindW, len(r.Label()))
		nameW = max(nameW, len([]rune(r.Name)))
		statW = max(statW, len(r.Status))
	}
	domW, nameW = min(domW, 44), min(nameW, 36)
	// col cuts s to n characters or pads it to n (by characters, not bytes).
	col := func(s string, n int) string {
		r := []rune(s)
		if len(r) > n {
			return string(r[:n-1]) + "…"
		}
		return s + strings.Repeat(" ", n-len(r))
	}
	for _, p := range projects {
		run := "stopped"
		switch p.RunState() {
		case "running":
			run = "running"
		case "partly":
			run = "partly running"
			if p.Degraded() == 0 {
				run = fmt.Sprintf("%d of %d running", p.Running(), len(p.Resources))
			}
		}
		fmt.Printf("\n%s  (%s · %s)\n", p.Title(), p.Kinds(), run)
		for _, r := range p.Resources {
			where := ""
			if !r.Local() {
				where = "  [remote: " + r.ServerName + "]"
			}
			fmt.Printf("  %s  %s  %s  %s  %s%s\n", col(domainsOf(r), domW), col(r.Label(), kindW),
				col(r.Name, nameW), col(r.Status, statW), r.UUID, where)
		}
	}
	fmt.Println("\nBack up a whole project: coolify-mirror backup --project NAME (or one of its domains)")
	fmt.Println("Every domain and field: coolify-mirror list --json")
	return nil
}

// --- backup ----------------------------------------------------------------------

// backupFlags are the options of `backup`; `schedule add` checks them with
// the same parser so a timer never starts with options that fail every night.
type backupFlags struct {
	full, all, noDeps, includeBackups, serve, openFW bool
	data, incremental, keepSet                       bool
	keepDaily, keepWeekly, keepMonthly, keepHourly   int
	projects, domains, uuids, consistency, images    string
	output, mode, host, to, notifyOn, schedName      string
	port, keepRemote, keepLocal                      int
}

// retention is what stays at the destination.
func (o *backupFlags) retention() engine.Retention {
	return engine.Retention{Last: o.keepRemote, Hourly: o.keepHourly, Daily: o.keepDaily, Weekly: o.keepWeekly, Monthly: o.keepMonthly}
}

func parseBackupFlags(args []string) (*backupFlags, error) {
	o := &backupFlags{}
	fs := flag.NewFlagSet("backup", flag.ContinueOnError)
	fs.BoolVar(&o.full, "full", false, "")
	fs.StringVar(&o.projects, "project", "", "")
	fs.StringVar(&o.domains, "domain", "", "")
	fs.StringVar(&o.uuids, "uuid", "", "")
	fs.BoolVar(&o.all, "all", false, "")
	fs.BoolVar(&o.noDeps, "no-deps", false, "")
	fs.StringVar(&o.consistency, "consistency", engine.ConsistencyPause, "")
	fs.StringVar(&o.images, "images", engine.ImagesApps, "")
	fs.BoolVar(&o.includeBackups, "include-backups", false, "")
	fs.StringVar(&o.output, "output", engine.BackupsDir, "")
	fs.BoolVar(&o.serve, "serve", false, "")
	fs.StringVar(&o.mode, "mode", engine.ShareDirect, "")
	fs.IntVar(&o.port, "port", engine.DefaultPort, "")
	fs.StringVar(&o.host, "host", "", "")
	fs.BoolVar(&o.openFW, "open-firewall", false, "")
	fs.StringVar(&o.to, "to", "", "")
	fs.IntVar(&o.keepRemote, "keep-remote", 7, "")
	fs.IntVar(&o.keepLocal, "keep-local", 0, "")
	fs.IntVar(&o.keepDaily, "keep-daily", 0, "")
	fs.IntVar(&o.keepHourly, "keep-hourly", 0, "")
	fs.IntVar(&o.keepWeekly, "keep-weekly", 0, "")
	fs.IntVar(&o.keepMonthly, "keep-monthly", 0, "")
	fs.BoolVar(&o.data, "data", false, "")
	fs.BoolVar(&o.incremental, "incremental", false, "")
	fs.StringVar(&o.notifyOn, "notify", "", "")
	fs.StringVar(&o.schedName, "schedule-name", "", "")
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected %q (options start with --)", fs.Arg(0))
	}
	switch o.consistency {
	case engine.ConsistencyPause, engine.ConsistencyStop, engine.ConsistencyLive:
	default:
		return nil, fmt.Errorf("--consistency %q: use pause, stop or live", o.consistency)
	}
	imagesSet := false
	fs.Visit(func(f *flag.Flag) {
		imagesSet = imagesSet || f.Name == "images"
		o.keepSet = o.keepSet || strings.HasPrefix(f.Name, "keep-") && f.Name != "keep-local"
	})
	if o.incremental {
		if o.to == "" {
			return nil, errors.New("--incremental needs --to DEST (an rclone remote or a folder): the repository lives there")
		}
		if o.serve {
			return nil, errors.New("--incremental and --serve do not go together")
		}
		if !o.keepSet {
			// Frequent small backups: a day of them, then thinner with age.
			o.keepRemote, o.keepDaily, o.keepWeekly, o.keepMonthly = 24, 7, 4, 6
		}
	}
	if o.data {
		// A data backup: records, secrets, volumes and databases; only the
		// images that could not be built or pulled again.
		if imagesSet && o.images != engine.ImagesNeeded {
			return nil, fmt.Errorf("--data stores only the images that cannot be built or pulled again; leave out --images %s", o.images)
		}
		o.images = engine.ImagesNeeded
	}
	switch o.images {
	case engine.ImagesApps, engine.ImagesAll, engine.ImagesNone, engine.ImagesNeeded:
	default:
		return nil, fmt.Errorf("--images %q: use apps, all, needed or none", o.images)
	}
	if o.keepRemote < 0 || o.keepLocal < 0 || o.keepHourly < 0 || o.keepDaily < 0 || o.keepWeekly < 0 || o.keepMonthly < 0 {
		return nil, errors.New("--keep-remote, --keep-daily, --keep-weekly, --keep-monthly and --keep-local take 0 or more")
	}
	switch o.notifyOn {
	case "", "always", "failure", "never":
	default:
		return nil, fmt.Errorf("--notify %q: use always, failure or never", o.notifyOn)
	}
	return o, nil
}

func cmdBackup(ctx context.Context, args []string) error {
	o, err := parseBackupFlags(args)
	if err != nil {
		return err
	}
	full, projects, domains, uuids, all, noDeps := &o.full, &o.projects, &o.domains, &o.uuids, &o.all, &o.noDeps
	consistency, images, includeBackups, output, serve := &o.consistency, &o.images, &o.includeBackups, &o.output, &o.serve
	mode, port, host, openFW := &o.mode, &o.port, &o.host, &o.openFW
	var off *offsiteRun // --to: upload, check, then free the disk here
	if o.to != "" {
		if *serve {
			return errors.New("--to and --serve do not go together")
		}
		off = &offsiteRun{dest: o.to, localDir: o.output, keepRemote: o.retention(), keepLocal: o.keepLocal, notifyOn: o.notifyOn, name: o.schedName, started: time.Now()}
		if o.schedName != "" {
			engine.LockWait = 6 * time.Hour // a timer waits for a backup or restore that is still running
		}
	}
	// Coolify first: its mail and Telegram settings report a failing destination.
	in, err := detect(ctx)
	if off != nil {
		if perr := off.precheck(ctx); perr != nil {
			return off.fail(ctx, in, perr)
		}
	}
	if err != nil {
		return off.fail(ctx, in, err)
	}
	req := engine.BackupRequest{Mode: engine.ModeSelective, OutputDir: *output, Consistency: *consistency,
		Images: *images, IncludeBackups: *includeBackups}
	if o.incremental {
		req.Repo = &engine.RepoJob{Dest: o.to, Job: o.schedName, Keep: o.retention()}
	}
	if *full {
		req.Mode = engine.ModeFull
	} else {
		rs, err := in.ListResources(ctx)
		if err != nil {
			return off.fail(ctx, in, err)
		}
		sel, err := selectResources(rs, *all, splitList(*projects), splitList(*domains), splitList(*uuids))
		if err != nil {
			return off.fail(ctx, in, err)
		}
		if !*noDeps {
			deps, err := engine.ResolveDependencies(ctx, in, sel, rs)
			if err != nil {
				return off.fail(ctx, in, err)
			}
			for _, d := range deps {
				fmt.Printf("+ adding %s %q - %s\n", d.Resource.Label(), d.Resource.Name, d.Reason)
				sel = append(sel, d.Resource)
			}
		}
		req.Resources = sel
	}
	pr := engine.NewProgress("Backup")
	stopPrint := printProgress(pr)
	res, err := engine.Backup(ctx, in, req, pr)
	stopPrint()
	if err != nil {
		return off.fail(ctx, in, err)
	}
	if off != nil && o.incremental {
		return off.finishRepo(ctx, in, res)
	}
	if off != nil {
		return off.finish(ctx, in, res)
	}
	fmt.Printf("\nBackup complete in %s\n  file: %s\n  size: %s (data: %s)\n  key:  %s\n",
		engine.HumanDuration(res.Duration), res.Path, engine.HumanBytes(res.Size), engine.HumanBytes(res.RawBytes), res.Key)
	if l := engine.ImagesLine(res.Manifest); l != "" {
		fmt.Println("  " + l)
	}
	if !*serve {
		fmt.Printf("\nShare it with:  %s serve %s\n", os.Args[0], res.Path)
		return nil
	}
	return serveLoop(ctx, in, res.Path, res.Key, engine.ShareOptions{Mode: *mode, Port: *port, Host: *host, OpenFirewall: *openFW, Dedicated: true}, 0)
}

func selectResources(rs []coolify.Resource, all bool, projects, domains, uuids []string) ([]coolify.Resource, error) {
	var sel []coolify.Resource
	seen := map[string]bool{}
	add := func(r coolify.Resource) {
		if !seen[r.UUID] {
			seen[r.UUID] = true
			sel = append(sel, r)
		}
	}
	for _, r := range rs {
		if all && r.Local() {
			add(r)
		}
	}
	// A project brings everything in it (all its environments, unless named
	// as project/environment); resources on remote servers are left out.
	grouped := coolify.GroupProjects(rs)
	for _, name := range projects {
		found := false
		for _, p := range grouped {
			if !coolify.MatchProject(p, name) {
				continue
			}
			found = true
			local, remote := p.Local()
			for _, r := range local {
				add(r)
			}
			if len(remote) > 0 {
				fmt.Printf("! project %s: %d resource(s) on remote servers are not included\n", p.Title(), len(remote))
			}
		}
		if !found {
			return nil, fmt.Errorf("no project %q (use its name as in Coolify, name/environment, or one of its domains - see: coolify-mirror list)", name)
		}
	}
	for _, d := range domains {
		found := false
		for _, r := range rs {
			for _, rd := range r.Domains {
				if strings.EqualFold(coolify.Host(rd), coolify.Host(d)) || strings.EqualFold(strings.Split(coolify.Host(rd), "/")[0], d) {
					add(r)
					found = true
				}
			}
		}
		if !found {
			return nil, fmt.Errorf("no resource serves domain %q", d)
		}
	}
	for _, u := range uuids {
		found := false
		for _, r := range rs {
			if r.UUID == u {
				add(r)
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("no resource with uuid %q", u)
		}
	}
	if len(sel) == 0 {
		return nil, errors.New("nothing selected: use --project, --domain, --uuid, --all or --full")
	}
	return sel, nil
}

// printProgress prints step changes and a percentage line (non-interactive mode).
func printProgress(pr *engine.Progress) func() {
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		states := map[int]engine.StepState{}
		lastPct := time.Now()
		tick := time.NewTicker(500 * time.Millisecond)
		defer tick.Stop()
		emit := func(v engine.View) {
			for i, s := range v.Steps {
				prev, seen := states[i]
				if seen && prev == s.State {
					continue
				}
				states[i] = s.State
				switch s.State {
				case engine.Running:
					fmt.Printf("  … %s %s\n", s.Title, s.Detail)
				case engine.Done:
					fmt.Printf("  ✓ %s  %s\n", s.Title, s.Note)
				case engine.Failed:
					fmt.Printf("  ✗ %s  %v\n", s.Title, s.Err)
				case engine.Skipped:
					fmt.Printf("  - %s  %s\n", s.Title, s.Note)
				}
			}
		}
		for {
			v := pr.Snapshot()
			emit(v)
			if time.Since(lastPct) > 5*time.Second && !v.Finished && v.TotalBytes > 0 {
				lastPct = time.Now()
				fmt.Printf("  [%3.0f%%] %s / %s  (%s)\n", v.Fraction()*100, engine.HumanBytes(v.DoneBytes), engine.HumanBytes(v.TotalBytes), engine.HumanDuration(v.Elapsed))
			}
			select {
			case <-done:
				v := pr.Snapshot()
				emit(v)
				for _, w := range v.Warnings {
					fmt.Println("  ! " + w)
				}
				return
			case <-tick.C:
			}
		}
	}()
	return func() {
		close(done)
		<-finished
	}
}

// --- serve -----------------------------------------------------------------------

func cmdServe(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	key := fs.String("key", "", "")
	mode := fs.String("mode", engine.ShareDirect, "")
	port := fs.Int("port", engine.DefaultPort, "")
	host := fs.String("host", "", "")
	openFW := fs.Bool("open-firewall", false, "")
	detach := fs.Bool("detach", false, "")
	ttl := fs.Duration("ttl", 24*time.Hour, "")
	token := fs.String("token", "", "")
	_ = fs.Bool("foreground", false, "")
	file, rest := firstArg(args)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if file == "" {
		return errors.New("usage: coolify-mirror serve FILE")
	}
	if *key == "" {
		*key = os.Getenv(engine.KeyEnv)
	}
	if *key == "" {
		if b, err := os.ReadFile(file + ".key"); err == nil {
			*key = strings.TrimSpace(string(b))
		}
	}
	if *key == "" {
		return errors.New("no key: pass --key (it was printed when the backup was created)")
	}
	_ = token // accepted for compatibility; the share code is kept with COOLIFY_MIRROR_SECRET
	opt := engine.ShareOptions{Mode: *mode, Port: *port, Host: *host, OpenFirewall: *openFW, Secret: os.Getenv(engine.SecretEnv), Dedicated: true}
	if *detach {
		pid, logf, err := engine.Detach(file, *key, opt, *ttl)
		if err != nil {
			return err
		}
		fmt.Printf("sharing in the background (pid %d, stops after %s); the link is in %s\n", pid, *ttl, logf)
		return nil
	}
	in, err := detect(ctx)
	if err != nil {
		return err
	}
	return serveLoop(ctx, in, file, *key, opt, *ttl)
}

func firstArg(args []string) (string, []string) {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a, append(append([]string{}, args[:i]...), args[i+1:]...)
		}
	}
	return "", args
}

func serveLoop(ctx context.Context, in *coolify.Instance, file, key string, opt engine.ShareOptions, ttl time.Duration) error {
	if opt.Mode == engine.ShareDirect && engine.UFWBlocks(ctx, opt.Port) && !opt.OpenFirewall {
		fmt.Printf("note: ufw is active and port %d is not open; add --open-firewall or run: ufw allow %d/tcp\n", opt.Port, opt.Port)
	}
	sh, err := engine.StartShare(ctx, in, file, key, opt)
	if err != nil {
		return err
	}
	defer sh.Stop()
	fmt.Printf("\nSharing %s (%s mode)\n\n  On the other Coolify server, run one of these:\n\n", filepath.Base(file), sh.Mode)
	fmt.Printf("  coolify-mirror not installed there yet - installs it and restores:\n    %s\n\n", sh.RestoreCommand())
	fmt.Printf("  coolify-mirror already installed there:\n    %s\n\n", sh.RestoreLocalCommand())
	fmt.Printf("  Share code: %s\n", sh.Code)
	fmt.Printf("  No GitHub access there? This gets the tool from this server instead:\n    %s\n\n", sh.ToolCommand())
	fmt.Println("Waiting for downloads - press Ctrl+C to stop sharing.")
	var expire <-chan time.Time
	if ttl > 0 {
		expire = time.After(ttl)
	}
	last := time.Time{}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-expire:
			fmt.Println("share expired")
			return nil
		case e := <-sh.Events:
			if e.Complete {
				fmt.Printf("  ✓ %s downloaded the complete backup (%s)\n", e.Remote, engine.HumanBytes(e.Total))
			} else if time.Since(last) > 2*time.Second {
				last = time.Now()
				fmt.Printf("  … %s: %s / %s\n", e.Remote, engine.HumanBytes(e.Sent), engine.HumanBytes(e.Total))
			}
		}
	}
}

func cmdServeInternal(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("serve-internal", flag.ContinueOnError)
	file := fs.String("file", "", "")
	binary := fs.String("binary", "", "")
	token := fs.String("token", "", "")
	listen := fs.String("listen", ":8080", "")
	ttl := fs.Duration("ttl", 24*time.Hour, "")
	tlsDir := fs.String("tls-dir", "", "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	certPEM, err := os.ReadFile(filepath.Join(*tlsDir, "cert.pem"))
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(filepath.Join(*tlsDir, "key.pem"))
	if err != nil {
		return err
	}
	cert, err := transfer.LoadCert(certPEM, keyPEM)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	srv := &transfer.Server{File: *file, Token: *token, Binary: *binary, Cert: cert, OnEvent: func(e transfer.Event) { _ = enc.Encode(e) }}
	if b, err := os.ReadFile(filepath.Join(*tlsDir, "key.blob")); err == nil {
		srv.KeyBlob = b
	}
	if _, err := srv.Listen(*listen); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
	case <-time.After(*ttl): // never share forever, even if the parent is gone
	}
	srv.Close()
	return nil
}

// --- restore ---------------------------------------------------------------------

func cmdRestore(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	key := fs.String("key", "", "")
	yes := fs.Bool("yes", false, "")
	onConflict := fs.String("on-conflict", "copy", "")
	team := fs.Int64("team", 0, "")
	noStart := fs.Bool("no-start", false, "")
	verifyRedeploy := fs.Bool("verify-redeploy", false, "")
	keepDownload := fs.Bool("keep-download", false, "")
	panelURL := fs.String("panel-url", engine.PanelKeep, "")
	recoveryKey := fs.String("recovery-key", "", "")
	recoveryKeyFile := fs.String("recovery-key-file", "", "")
	_ = fs.Bool("latest", true, "") // a folder or a remote folder always gives its newest backup
	snapshot := fs.String("snapshot", "", "")
	var setDomains multiFlag
	fs.Var(&setDomains, "set-domain", "")
	src, rest := firstArg(args)
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if src == "" {
		return errors.New("usage: coolify-mirror restore CODE|LINK|FILE")
	}
	// In a terminal without options: the same interactive restore as the menu.
	if !*yes && *key == "" && *recoveryKey == "" && *recoveryKeyFile == "" && !*noStart && !*verifyRedeploy && len(setDomains) == 0 && *panelURL == engine.PanelKeep && *snapshot == "" &&
		term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd())) {
		return ui.RunRestore(ctx, src)
	}
	if *key == "" && *recoveryKeyFile != "" {
		b, err := os.ReadFile(*recoveryKeyFile)
		if err != nil {
			return err
		}
		*recoveryKey = strings.TrimSpace(string(b))
	}
	if *key == "" {
		*key = strings.TrimSpace(*recoveryKey)
	}
	if *key == "" {
		*key = os.Getenv(engine.KeyEnv)
	}
	domainMap, err := parseSetDomains(setDomains)
	if err != nil {
		return err
	}
	in, err := detect(ctx)
	if err != nil {
		return err
	}
	pr := engine.NewProgress("Download")
	stop := printProgress(pr)
	f, err := engine.Fetch(ctx, engine.WithSnapshot(src, *snapshot), *key, pr)
	stop()
	if err != nil {
		return err
	}
	m := f.Manifest
	fmt.Printf("\nBackup from %s (%s, Coolify %s) taken %s - %s, %d resource(s), %s of data\n",
		m.Source.Hostname, m.Source.IPv4, m.Source.CoolifyVersion, m.CreatedAt.Local().Format("2006-01-02 15:04"),
		m.Mode, len(m.Resources), engine.HumanBytes(m.TotalBytes))
	for _, r := range m.Resources {
		fmt.Printf("  - %-12s %-28s %s\n", r.Label(), r.Name, strings.Join(hosts(r.Domains), ", "))
	}

	var report *engine.RestoreReport
	shown := map[string]bool{}
	if m.Mode == engine.ModeFull {
		chk, err := engine.CheckFull(ctx, in, f)
		if err != nil {
			return err
		}
		if len(chk.Blockers) > 0 {
			return errors.New("restore not allowed:\n  - " + strings.Join(chk.Blockers, "\n  - "))
		}
		for _, w := range chk.CoolifyWarnings {
			fmt.Println("Coolify:", w)
		}
		if chk.ArchProblem != "" {
			fmt.Println("WARNING:", chk.ArchProblem)
		}
		if len(chk.ExistingVolumes) > 0 {
			fmt.Printf("Volumes that already exist here get the backup's data (their current data is kept in *.cm-old-* volumes): %s\n", strings.Join(chk.ExistingVolumes, ", "))
		}
		fmt.Println("\nFULL RESTORE: this empty Coolify becomes an exact copy of the source (users, settings, keys, every resource).")
		if len(chk.RemoteServers) > 0 {
			fmt.Printf("The restored Coolify will also manage these remote servers: %s - stop the old Coolify to avoid two controllers.\n", strings.Join(chk.RemoteServers, ", "))
		}
		if !*yes && !confirm("Type 'yes' to replace this Coolify") {
			return errors.New("aborted")
		}
		pr := engine.NewProgress("Restore")
		stop := printProgress(pr)
		report, err = engine.ApplyFull(ctx, in, f, pr, engine.FullOptions{PanelURL: *panelURL})
		stop()
		if err != nil {
			return err
		}
		// Coolify now runs with the source APP_KEY.
		if in, err = coolify.Detect(ctx); err != nil {
			return err
		}
	} else {
		if b := engine.PreflightSelective(ctx, in, f); len(b) > 0 {
			return errors.New("restore not allowed:\n  - " + strings.Join(b, "\n  - "))
		}
		sr, err := engine.PrepareSelective(ctx, in, f, *team)
		if err != nil {
			return err
		}
		decisions := map[string]dbx.Decision{}
		for _, c := range sr.Conflicts {
			d := dbx.NewCopy
			if *onConflict == "skip" {
				d = dbx.Skip
			}
			decisions[c.UUID] = d
			fmt.Printf("  ! %s %q already exists here - %s\n", c.Label(), c.Name, map[dbx.Decision]string{dbx.NewCopy: "restoring as a copy", dbx.Skip: "skipped"}[d])
		}
		if err := sr.Build(ctx, decisions); err != nil {
			return err
		}
		for _, n := range sr.Plan.Notes {
			shown[n] = true
			fmt.Println("  note:", n)
		}
		for _, v := range sr.ExistingVolumes {
			fmt.Println("  ! volume exists (gets the backup's data; its current data is kept aside):", v)
		}
		for _, h := range sr.HostPaths {
			switch {
			case h.Same:
				fmt.Println("  host file already identical here, kept:", h.Path)
			case h.Shared:
				fmt.Println("  ! host folder shared with the original resource, not overwritten:", h.Path)
			case h.Exists:
				fmt.Println("  ! host folder exists (current content moved aside, then restored):", h.Path)
			default:
				fmt.Println("  host folder restored:", h.Path)
			}
		}
		for _, d := range sr.DomainClashes {
			fmt.Println("  ! domain clash:", d)
		}
		for _, w := range sr.Warnings {
			fmt.Println("  !", w)
		}
		for _, w := range sr.CoolifyWarnings {
			fmt.Println("  coolify:", w)
		}
		if !*yes && !confirm("Restore these resources into this Coolify?") {
			return errors.New("aborted")
		}
		pr := engine.NewProgress("Restore")
		stop := printProgress(pr)
		report, err = sr.Apply(ctx, pr)
		stop()
		if err != nil {
			return err
		}
	}
	for _, n := range report.Notes {
		if !shown[n] {
			shown[n] = true
			fmt.Println("  note:", n)
		}
	}
	if err := cliDomains(ctx, in, report, domainMap, !*yes); err != nil {
		// The resources are restored; a clashing one simply stays stopped.
		fmt.Println("  ! domains were not changed:", err, "- change them in Coolify")
	}
	if len(report.Wildcards) > 0 {
		printDNSNotice(ctx, in, report.Wildcards)
		// Again at the very end, where it is read last.
		defer printDNSNotice(ctx, in, report.Wildcards)
	}
	for _, p := range report.Problems {
		fmt.Println("  ✗", p)
	}
	if *noStart {
		if len(report.Problems) > 0 {
			return fmt.Errorf("restored, but %d dependency problem(s) remain - the next deploy would fail", len(report.Problems))
		}
		fmt.Println("\nRestored. Start the resources from the Coolify dashboard.")
		return nil
	}
	fmt.Println("\nStarting resources through Coolify…")
	pr = engine.NewProgress("Start")
	stop = printProgress(pr)
	results, err := engine.StartResources(ctx, in, report.Resources, pr)
	stop()
	if err != nil {
		return err
	}
	failed, held, stopped := 0, 0, 0
	for _, r := range results {
		mark := "✓"
		switch {
		case !r.OK:
			mark, failed = "✗", failed+1
		case r.Resource.Hold != "":
			mark, held = "!", held+1
		case r.Stopped:
			mark, stopped = "-", stopped+1
		}
		fmt.Printf("  %s %-28s %s\n", mark, r.Resource.Name, r.Message)
	}
	if v := engine.Verdict(failed, held, report.Problems); v != "" {
		return errors.New(v)
	}
	redeployed := false
	if *verifyRedeploy {
		fmt.Println("\nRebuilding the applications on this server to prove the next deploy works…")
		pr = engine.NewProgress("Redeploy check")
		stop = printProgress(pr)
		checks, err := engine.VerifyRedeploy(ctx, in, report.Resources, pr)
		stop()
		if err != nil {
			return err
		}
		bad := 0
		for _, r := range checks {
			mark := "✓"
			if !r.OK {
				mark, bad = "✗", bad+1
			}
			fmt.Printf("  %s %-28s %s\n", mark, r.Resource.Name, r.Message)
		}
		if bad > 0 {
			return fmt.Errorf("Restored and running, but NOT redeployable: %d application(s) failed to rebuild here - a dependency of their build is missing on this server (see the deployment log in Coolify)", bad)
		}
		redeployed = len(checks) > 0
	}
	if f.Downloaded && !*keepDownload {
		if err := os.Remove(f.Path); err == nil {
			fmt.Println("  note: the downloaded backup copy was deleted (the source server still has it)")
		}
	}
	if stopped > 0 {
		fmt.Printf("\nDone. %d resource(s) are stopped, as they were on the source; everything else is running and verified.\n", stopped)
	} else {
		fmt.Println("\nSUCCESS. Every resource is running, stable and reachable through the proxy.")
	}
	if redeployed {
		fmt.Println("Every application was also rebuilt here from its source and runs: later deploys work on this server.")
	}
	fmt.Println("Scheduled tasks/backups run here now too - disable them on the old server once you switch.")
	return nil
}

// cmdStartAll starts, through Coolify, every local resource without a running
// container (for example after an interrupted restore).
func cmdStartAll(ctx context.Context) error {
	in, err := detect(ctx)
	if err != nil {
		return err
	}
	rs, err := in.ListResources(ctx)
	if err != nil {
		return err
	}
	var todo []dbx.PlannedResource
	for _, r := range rs {
		if !r.Local() {
			continue
		}
		cs, err := engine.OwnContainers(ctx, r.UUID, "status=running")
		if err == nil && len(cs) > 0 {
			continue
		}
		pr := dbx.PlannedResource{Resource: r, SourceUUID: r.UUID, WasRunning: true}
		if r.Table == "applications" {
			// The commit of its last successful deployment: its images are
			// tagged with it (a restored application can start from them).
			pr.Commit, _ = in.Scalar(ctx, "SELECT q.commit FROM application_deployment_queues q JOIN applications a ON a.id::text = q.application_id"+
				" WHERE a.uuid = "+coolify.SQLString(r.UUID)+" AND q.status = 'finished' AND q.pull_request_id = 0 ORDER BY q.id DESC LIMIT 1")
		}
		todo = append(todo, pr)
		fmt.Printf("  - %s (%s)\n", r.Name, r.Label())
	}
	if len(todo) == 0 {
		fmt.Println("Every resource on this server already has running containers.")
		return nil
	}
	pr := engine.NewProgress("Start")
	stop := printProgress(pr)
	results, err := engine.StartResources(ctx, in, todo, pr)
	stop()
	if err != nil {
		return err
	}
	failed := 0
	for _, r := range results {
		if !r.OK {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d resource(s) did not start - see the Coolify dashboard", failed)
	}
	return nil
}

func hosts(ds []string) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = coolify.ShowHost(d)
	}
	return out
}

func confirm(q string) bool {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return false
	}
	flushInput(int(os.Stdin.Fd()))
	fmt.Printf("%s [yes/No]: ", q)
	asked := time.Now()
	in := bufio.NewReader(os.Stdin)
	for {
		line, err := in.ReadString('\n')
		s := strings.ToLower(strings.TrimSpace(line))
		// An empty line faster than anyone can type is the tail of the
		// Enter that started the command (CR LF terminals), not an answer.
		if s == "" && err == nil && time.Since(asked) < 150*time.Millisecond {
			continue
		}
		return s == "y" || s == "yes"
	}
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// parseSetDomains checks --set-domain OLD=NEW values before anything is
// restored. NEW "-" removes the domain.
func parseSetDomains(set []string) (map[string]string, error) {
	repl := map[string]string{}
	for _, kv := range set {
		old, nw, ok := strings.Cut(kv, "=")
		old, nw = strings.TrimSpace(old), strings.TrimSpace(nw)
		if !ok || old == "" || nw == "" {
			return nil, fmt.Errorf("--set-domain %q: use OLD=NEW (NEW - removes the domain)", kv)
		}
		if nw != "-" {
			if strings.Contains(nw, ",") {
				return nil, fmt.Errorf("--set-domain %q: one domain per flag", kv)
			}
			if _, err := engine.NormalizeDomains(nw); err != nil {
				return nil, fmt.Errorf("--set-domain %q: %w", kv, err)
			}
		}
		repl[coolify.Host(old)] = nw
	}
	return repl, nil
}

// cliDomains applies --set-domain OLD=NEW and, when interactive, asks for
// every restored domain as the last step before starting.
func cliDomains(ctx context.Context, in *coolify.Instance, rep *engine.RestoreReport, repl map[string]string, ask bool) error {
	fields, err := engine.DomainFields(ctx, in, rep.Resources)
	if err != nil || len(fields) == 0 {
		return err
	}
	ask = ask && term.IsTerminal(int(os.Stdin.Fd()))
	if ask {
		fmt.Println("\nDomains (last step before starting). Enter = keep, '-' = no domain, several: comma separated.")
	}
	rd := bufio.NewReader(os.Stdin)
	for i := range fields {
		f := &fields[i]
		var parts []string
		for _, d := range coolify.SplitDomains(f.Value) {
			scheme := "https://"
			if strings.HasPrefix(d, "http://") {
				scheme = "http://"
			}
			if nw, ok := repl[coolify.Host(d)]; ok {
				if nw == "-" {
					continue
				}
				if !strings.Contains(nw, "://") {
					nw = scheme + nw
				}
				d = nw
			}
			parts = append(parts, d)
		}
		f.Value = strings.Join(parts, ",")
		for ask {
			fmt.Printf("  %s [%s]: ", f.Label, f.Value)
			line, _ := rd.ReadString('\n')
			line = strings.TrimSpace(line)
			if line == "" {
				break
			}
			if line == "-" {
				f.Value = ""
				break
			}
			v, err := engine.NormalizeDomains(line)
			if err != nil {
				fmt.Println("   ", err)
				continue
			}
			f.Value = v
			break
		}
		if v, err := engine.NormalizeDomains(f.Value); err != nil {
			return fmt.Errorf("%s: %w", f.Label, err)
		} else {
			f.Value = v
		}
	}
	rep.Wildcards, err = engine.ApplyDomains(ctx, in, rep.Resources, fields)
	return err
}

// printDNSNotice prints the DNS warning in red (when the output is a terminal).
func printDNSNotice(ctx context.Context, in *coolify.Instance, wild []string) {
	ip, _ := in.PublicIPs(ctx)
	red, reset := "", ""
	if term.IsTerminal(int(os.Stdout.Fd())) {
		red, reset = "\033[1;31m", "\033[0m"
	}
	fmt.Println()
	fmt.Println(red + "!!! " + engine.DNSNoticeTitle + reset)
	for _, l := range engine.DNSNotice(wild, ip) {
		fmt.Println(red + "    " + l + reset)
	}
}

// cmdRepairPanel gives this server's Coolify its own panel address and IPs
// back and rebuilds the proxy route of the panel (for servers restored with a
// whole-server backup by a version before 1.9.7).
func cmdRepairPanel(ctx context.Context, args []string) error {
	in, err := detect(ctx)
	if err != nil {
		return err
	}
	cur, err := engine.ReadPanel(ctx, in)
	if err != nil {
		return err
	}
	want := ""
	if len(args) > 0 {
		want = args[0]
	} else if term.IsTerminal(int(os.Stdin.Fd())) {
		shown := cur.URL
		if shown == "" {
			shown = "none (http://IP:8000)"
		}
		fmt.Printf("Panel address now: %s\nEnter = keep it, '-' = no domain (open the panel at http://IP:8000), or type the address of this server's panel: ", shown)
		line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
		want = strings.TrimSpace(line)
	}
	p, problems, err := engine.RepairPanel(ctx, in, want)
	if err != nil {
		return err
	}
	shown := p.URL
	if shown == "" {
		shown = "http://" + p.IPv4 + ":8000"
	}
	fmt.Printf("Panel: %s  (public IPv4 %s)\n", shown, p.IPv4)
	if len(problems) > 0 {
		for _, pr := range problems {
			fmt.Println("  ! " + pr)
		}
		return errors.New("the panel does not answer everywhere yet - check the DNS of its address and the firewall (ports 80, 443, 8000)")
	}
	fmt.Println("OK: the panel answers" + map[bool]string{true: " on port 8000 and through the proxy", false: " on port 8000"}[p.URL != ""])
	return nil
}
