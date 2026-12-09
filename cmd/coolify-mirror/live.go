package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/coolify"
	"github.com/mtalavi/coolify-mirror/internal/engine"
)

// cmdLive is `live add|list|status|remove|run`: the live backup service.
func cmdLive(ctx context.Context, args []string) error {
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	switch sub {
	case "add":
		return liveAdd(ctx, args)
	case "list", "ls", "status":
		list := engine.ListLive()
		if len(args) > 0 {
			c, err := engine.LoadLive(args[0])
			if err != nil {
				return err
			}
			list = []engine.LiveConfig{*c}
		}
		if len(list) == 0 {
			fmt.Println("No live backup. Start one, e.g.:\n  sudo coolify-mirror live add --full --data --to gdrive:coolify-live")
			return nil
		}
		for _, c := range list {
			printLive(ctx, c)
		}
		return nil
	case "remove", "rm":
		if len(args) == 0 {
			return errors.New("usage: coolify-mirror live remove NAME")
		}
		if err := engine.RemoveLive(ctx, args[0]); err != nil {
			return err
		}
		fmt.Printf("Live backup %q stopped and removed here. Its repository at the destination stays.\n", args[0])
		return nil
	case "run":
		if len(args) == 0 {
			return errors.New("usage: coolify-mirror live run NAME")
		}
		return liveRun(ctx, args[0], len(args) > 1 && args[1] == "--once")
	}
	return fmt.Errorf("unknown: live %s (use add, list, status, remove)", sub)
}

func liveAdd(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("live add", flag.ContinueOnError)
	name := fs.String("name", "live", "")
	interval := fs.String("interval", "", "")
	wal := fs.String("wal", "", "")
	own := map[string]bool{"--name": true, "--interval": true, "--wal": true}
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		k, v, eq := strings.Cut(a, "=")
		switch {
		case own[k] && eq:
			if err := fs.Set(strings.TrimPrefix(k, "--"), v); err != nil {
				return err
			}
		case own[a]:
			if i+1 >= len(args) {
				return fmt.Errorf("%s needs a value", a)
			}
			if err := fs.Set(strings.TrimPrefix(a, "--"), args[i+1]); err != nil {
				return err
			}
			i++
		default:
			rest = append(rest, a)
		}
	}
	if !hasFlag(rest, "--to") {
		return errors.New("say where the live backup goes: --to name:folder (an rclone remote) or --to /mnt/backups")
	}
	if !hasFlag(rest, "--full") && !hasFlag(rest, "--all") && !hasFlag(rest, "--project") && !hasFlag(rest, "--domain") && !hasFlag(rest, "--uuid") {
		rest = append([]string{"--full"}, rest...)
	}
	if !hasFlag(rest, "--data") && !hasFlag(rest, "--images") {
		rest = append(rest, "--data") // images change rarely and are heavy: only those that cannot be had again
	}
	bf, err := parseBackupFlags(append(rest, "--incremental"))
	if err != nil {
		return err
	}
	cfg := engine.LiveConfig{Name: *name, Dest: bf.to, Args: rest, WAL: *wal, Keep: engine.DefaultLiveKeep}
	if bf.keepSet {
		cfg.Keep = bf.retention()
	}
	if *interval != "" {
		d, err := time.ParseDuration(*interval)
		if err != nil || d < time.Second {
			return fmt.Errorf("--interval %q: use a duration such as 30s, 2m or 10m", *interval)
		}
		cfg.Interval = int(d / time.Second)
	}
	o := &offsiteRun{dest: bf.to, localDir: bf.output}
	if err := o.precheck(ctx); err != nil {
		return err
	}
	every, class := engine.LiveInterval(ctx, &cfg)
	if cfg.Interval > 0 && time.Duration(cfg.Interval)*time.Second < every {
		fmt.Printf("! %s is a %s destination for small frequent uploads: the interval is raised to %s\n", bf.to, class, every)
	}
	if err := engine.AddLive(ctx, cfg); err != nil {
		return err
	}
	fmt.Printf("Live backup %q started: every %s (%s destination), what changed goes to the repository in %s.\n", cfg.Name, every, class, cfg.Dest)
	if cfg.WAL != "" {
		fmt.Println("PostgreSQL databases are followed by their change log (" + cfg.WAL + "): every committed change is received as it is written.")
	}
	fmt.Println("Waiting for its first run (the first one uploads everything) …")
	deadline := time.Now().Add(15 * time.Minute)
	for time.Now().Before(deadline) {
		st := engine.ReadLiveStatus(ctx, cfg.Name)
		if !st.LastOK.IsZero() {
			fmt.Printf("First run done: snapshot %s, %s uploaded in %s.\n", short(st.Snapshot), engine.HumanBytes(st.Uploaded), st.Took)
			break
		}
		if st.Error != "" {
			return fmt.Errorf("the first run failed: %s\nThe service keeps trying; see: sudo coolify-mirror live status", st.Error)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	fmt.Println("Status: sudo coolify-mirror live status · restore on any server: sudo coolify-mirror restore " + cfg.Dest + " --recovery-key …")
	return nil
}

func printLive(ctx context.Context, c engine.LiveConfig) {
	st := engine.ReadLiveStatus(ctx, c.Name)
	every, class := engine.LiveInterval(ctx, &c)
	state := "STOPPED"
	if st.Running {
		state = "running"
	}
	fmt.Printf("%s  %s  every %s (%s destination)  ->  %s  %s\n", c.Name, state, every, class, c.Dest, strings.Join(c.Args, " "))
	switch {
	case st.LastTry.IsZero():
		fmt.Println("  no run yet")
	case st.Error != "":
		fmt.Printf("  FAILING (%d in a row): %s\n", st.Fails, st.Error)
		if !st.LastOK.IsZero() {
			fmt.Printf("  last good run: %s (%s ago)\n", st.LastOK.Local().Format("2006-01-02 15:04:05"), engine.HumanDuration(time.Since(st.LastOK)))
		}
	default:
		fmt.Printf("  last check: OK %s (%s ago, took %s)\n", st.LastOK.Local().Format("2006-01-02 15:04:05"), engine.HumanDuration(time.Since(st.LastOK)), st.Took)
		if !st.LastChange.IsZero() {
			fmt.Printf("  last change uploaded: %s (%s ago), snapshot %s, %s\n", st.LastChange.Local().Format("2006-01-02 15:04:05"),
				engine.HumanDuration(time.Since(st.LastChange)), short(st.Snapshot), engine.HumanBytes(st.Uploaded))
		}
		fmt.Printf("  since the service started: %d check(s), %d snapshot(s), %s uploaded\n", st.Runs, st.Snapshots, engine.HumanBytes(st.Total))
	}
	if len(st.Physical) > 0 {
		fmt.Printf("  followed by their change log: %s\n", strings.Join(st.Physical, ", "))
	}
	fmt.Printf("  kept: %s\n", c.Keep)
}

// liveRequest builds the backup of one run from the saved scope flags.
func liveRequest(ctx context.Context, in *coolify.Instance, bf *backupFlags) (engine.BackupRequest, error) {
	req := engine.BackupRequest{Mode: engine.ModeSelective, Consistency: engine.ConsistencyLive, Images: bf.images, IncludeBackups: bf.includeBackups}
	if bf.full {
		req.Mode = engine.ModeFull
		return req, nil
	}
	rs, err := in.ListResources(ctx)
	if err != nil {
		return req, err
	}
	sel, err := selectResources(rs, bf.all, splitList(bf.projects), splitList(bf.domains), splitList(bf.uuids))
	if err != nil {
		return req, err
	}
	if !bf.noDeps {
		deps, err := engine.ResolveDependencies(ctx, in, sel, rs)
		if err != nil {
			return req, err
		}
		for _, d := range deps {
			sel = append(sel, d.Resource)
		}
	}
	req.Resources = sel
	return req, nil
}

// liveRun is the service: one run after another, each a complete snapshot
// of what changed, never closer together than the destination allows.
func liveRun(ctx context.Context, name string, once bool) error {
	cfg, err := engine.LoadLive(name)
	if err != nil {
		return err
	}
	bf, err := parseBackupFlags(append(append([]string{}, cfg.Args...), "--incremental"))
	if err != nil {
		return err
	}
	engine.LockWait = 30 * time.Minute // a scheduled backup or a restore may hold the lock
	every, class := engine.LiveInterval(ctx, cfg)
	logf := func(format string, a ...any) {
		fmt.Printf(time.Now().Format("15:04:05")+" "+format+"\n", a...)
	}
	logf("live backup %q: every %s to %s (%s destination)", name, every, cfg.Dest, class)
	var cover *engine.WALCover
	if cfg.WAL != "" {
		cover = &engine.WALCover{Job: name, Only: engine.WALOnly(cfg.WAL), Log: logf}
	}
	st := engine.LiveStatus{Name: name, Interval: every.String(), DestClass: class}
	parent := ""
	session := &engine.LiveSession{}
	warned := map[string]bool{}
	notified := false
	for {
		begin := time.Now()
		st.LastTry = begin
		in, err := detect(ctx)
		var res *engine.BackupResult
		if err == nil {
			var req engine.BackupRequest
			if req, err = liveRequest(ctx, in, bf); err == nil {
				req.Repo = &engine.RepoJob{Dest: cfg.Dest, Job: "live-" + name, Keep: cfg.Keep, Live: true, Parent: parent}
				if cover != nil {
					req.Repo.Physical = cover.Physical
				}
				pr := engine.NewProgress("Live")
				res, err = session.Run(ctx, in, req, pr)
				for _, w := range pr.Snapshot().Warnings {
					if !warned[w] {
						warned[w] = true
						logf("! %s", w)
					}
				}
			}
		}
		if ctx.Err() != nil {
			return nil
		}
		took := time.Since(begin)
		st.Took = engine.HumanDuration(took)
		if err != nil {
			st.Fails++
			st.Error = err.Error()
			parent = "" // look the repository up again
			logf("FAILED (%d in a row): %v", st.Fails, err)
			if st.Fails == 5 && !notified {
				notified = liveNotify(ctx, in, name, cfg.Dest, false, st.Error)
			}
		} else {
			if st.Fails >= 5 && notified {
				liveNotify(ctx, in, name, cfg.Dest, true, "")
			}
			notified = false
			st.Fails, st.Error = 0, ""
			st.LastOK = time.Now()
			st.Runs++
			st.Physical = res.Manifest.Physical
			parent = res.Snapshot
			if !res.Unchanged {
				st.Snapshot, st.Uploaded, st.LastChange = res.Snapshot, res.Uploaded, time.Now()
				st.Total += res.Uploaded
				st.Snapshots++
				logf("snapshot %s: %s uploaded in %s", short(res.Snapshot), engine.HumanBytes(res.Uploaded), st.Took)
			}
		}
		engine.SaveLiveStatus(st)
		if once {
			return err
		}
		wait := every - took
		if err != nil && wait < 30*time.Second {
			wait = 30 * time.Second // do not hammer a failing destination
		}
		if wait < time.Second {
			wait = time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// liveNotify reports a live backup that keeps failing (or works again).
func liveNotify(ctx context.Context, in *coolify.Instance, name, dest string, ok bool, problem string) bool {
	cfg, err := engine.LoadConfig()
	if err != nil || len(cfg.Notify.Channels()) == 0 || cfg.Notify.On == "never" {
		return false
	}
	host, _ := os.Hostname()
	subject := "coolify-mirror live backup FAILING - " + host
	body := fmt.Sprintf("The live backup %q of %s to %s failed 5 times in a row:\n\n%s\n\nIt keeps trying. Status: sudo coolify-mirror live status\n", name, host, dest, problem)
	if ok {
		subject = "coolify-mirror live backup works again - " + host
		body = fmt.Sprintf("The live backup %q of %s to %s works again.\n", name, host, dest)
	}
	_, errs := engine.Notify(ctx, in, cfg.Notify, subject, body)
	return len(errs) == 0
}
