package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/huh"

	"github.com/mtalavi/coolify-mirror/internal/coolify"
	"github.com/mtalavi/coolify-mirror/internal/engine"
)

const dataMenuName = "Data backup · live backup"

// dataBackup is the menu's data backup: what cannot be had again - the
// records and secrets of Coolify, the volumes and the databases - of the
// whole server or of the projects picked, once now or on a schedule. The
// applications come back from Git: Coolify builds them at the same commit.
func dataBackup(ctx context.Context, in *coolify.Instance) error {
	fmt.Println(boxed(sBox, sTitle.Render(dataMenuName)+"\n"+
		"Only what cannot be downloaded again: Coolify's records and secrets, the volumes\n"+
		"and the databases. After losing the server, restore it on a new one: Coolify builds\n"+
		"every app from Git at the same commit and connects it to its data.\n"+
		sMuted.Render("An image is kept only when it could be neither built from Git nor pulled from a registry.")))
	const whole, some = "whole", "some"
	scope := whole
	const once, timer, incr, live = "once", "timer", "incr", "live"
	when := timer
	if err := huh.NewForm(huh.NewGroup(
		huh.NewSelect[string]().Title("What to back up").Options(
			huh.NewOption("The whole server", whole),
			huh.NewOption("Projects I pick (by name or domain)", some),
		).Value(&scope),
		huh.NewSelect[string]().Title("When").Options(
			huh.NewOption("On a schedule, to Google Drive, S3, SFTP or a folder", timer),
			huh.NewOption("All day, only what changed (incremental, e.g. every 15 minutes)", incr),
			huh.NewOption("Live: within seconds of every change", live),
			huh.NewOption("Once, now (a file on this server, to share or keep)", once),
		).Value(&when),
	)).WithTheme(theme()).WithKeyMap(keys()).RunWithContext(ctx); err != nil {
		return err
	}
	all, err := withSpinner(ctx, "Reading projects and domains", func(ctx context.Context) ([]coolify.Resource, error) {
		return in.ListResources(ctx)
	})
	if err != nil {
		return err
	}
	req := engine.BackupRequest{Mode: engine.ModeFull, Images: engine.ImagesNeeded}
	what := []string{"--full", "--data"}
	summary := sBold.Render("The whole server") + sMuted.Render(" · data only")
	name := "data"
	if scope == some {
		if len(all) == 0 {
			fmt.Println(sWarn.Render("  This Coolify has no resources yet."))
			return errBack
		}
		picked, err := pickProjects(ctx, coolify.GroupProjects(all))
		var sel []coolify.Resource
		var names []string
		switch {
		case errors.Is(err, errSingle):
			if sel, err = pickResources(ctx, all); err != nil {
				return err
			}
			var uuids []string
			for _, r := range sel {
				uuids = append(uuids, r.UUID)
			}
			what = []string{"--uuid", strings.Join(uuids, ","), "--data"}
		case err != nil:
			return err
		default:
			for _, p := range picked {
				local, _ := p.Local()
				sel = append(sel, local...)
				// The project's id: the schedule keeps following it when it
				// is renamed and takes what is added to it later.
				names = append(names, p.UUID)
			}
			what = []string{"--project", strings.Join(names, ","), "--data"}
		}
		deps, err := withSpinner(ctx, "Looking for databases and services they depend on", func(ctx context.Context) ([]engine.Dependency, error) {
			return engine.ResolveDependencies(ctx, in, sel, all)
		})
		if err != nil {
			return err
		}
		for _, d := range deps {
			sel = append(sel, d.Resource)
		}
		req = engine.BackupRequest{Mode: engine.ModeSelective, Resources: sel, Images: engine.ImagesNeeded}
		summary = selectionSummary(sel, deps) + "\n" + sMuted.Render("data only")
		name = "data-projects"
	}
	if when == once {
		if err := reviewBackup(ctx, &req, summary, req.Mode == engine.ModeFull); err != nil {
			return err
		}
		return runBackup(ctx, in, req)
	}
	fmt.Println(boxed(sBox, summary))
	switch when {
	case incr:
		return incrementalWizard(ctx, in, what, name+"-incr", "coolify-data")
	case live:
		return liveWizard(ctx, in, what, "live", "coolify-live")
	}
	return scheduleWizard(ctx, in, what, name, "coolify-data")
}
