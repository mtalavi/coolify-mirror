package engine

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/coolify"
)

func TestComposeBuilds(t *testing.T) {
	got := composeBuilds(`# a raw compose file
services:
  web:
    build: .
    image: 'shop-web:${SOURCE_COMMIT:-unknown}'
    environment:
      build: not-a-key-of-the-service
  "worker":
    image: ghcr.io/acme/worker:1
    labels:
      - traefik.enable=true
  db:
    image: postgres:16
    build:
      context: ./db
networks:
  build:
    external: true
`)
	if !got["web"] || !got["db"] || got["worker"] || len(got) != 2 {
		t.Fatalf("services with a build section: %v", got)
	}
	if n := len(composeBuilds("not: [a compose, file")); n != 0 {
		t.Fatalf("a file without services gave %d", n)
	}
}

func TestImageNeedDecide(t *testing.T) {
	ctx := context.Background()
	pull := map[string]bool{"nginx:1.27": true, "ghcr.io/acme/api:3": true}
	n := &imageNeed{pullable: func(_ context.Context, ref string) bool { return pull[ref] },
		apps: map[string]appBuild{
			"gitapp":  {BuildPack: "nixpacks"},
			"compose": {BuildPack: "dockercompose", Builds: map[string]bool{"web": true}},
			"custom":  {BuildPack: "dockercompose", CustomBuild: true, Builds: map[string]bool{"web": true}},
			"image":   {BuildPack: "dockerimage"},
		}}
	app := func(uuid string) coolify.Resource { return coolify.Resource{Table: "applications", UUID: uuid} }
	cases := []struct {
		r        coolify.Resource
		ref, svc string
		keep     bool
		how      string
	}{
		{app("gitapp"), "gitapp:abc123", "", false, LeftGit},
		{app("compose"), "compose_web:abc123", "web", false, LeftGit},
		{app("compose"), "shop-web:abc123", "web", false, LeftGit},         // built by compose under its own name
		{app("compose"), "shop-worker:abc123", "worker", true, ""},         // no build section, in no registry
		{app("compose"), "ghcr.io/acme/api:3", "api", false, LeftRegistry}, // pulled
		{app("custom"), "shop-web:abc123", "web", true, ""},                // only this server is known to build it
		{app("image"), "nginx:1.27", "", false, LeftRegistry},
		{app("image"), "loaded-by-hand:1", "", true, ""},
		{coolify.Resource{Table: "standalone_postgresqls", UUID: "pg"}, "nginx:1.27", "", false, LeftRegistry},
		{coolify.Resource{Table: "services", UUID: "svc"}, "local-only:2", "x", true, ""},
	}
	for _, c := range cases {
		keep, how, _ := n.decide(ctx, c.r, c.ref, c.svc)
		if keep != c.keep || how != c.how {
			t.Errorf("%s %s: keep=%v how=%q, want keep=%v how=%q", c.r.UUID, c.ref, keep, how, c.keep, c.how)
		}
	}
	// A server that cannot reach Docker Hub keeps what it would have to build.
	n.hubDown = true
	if keep, _, _ := n.decide(ctx, app("gitapp"), "gitapp:abc123", ""); !keep {
		t.Error("without Docker Hub the built image must be kept")
	}
	if !n.keepsBuilt(app("gitapp")) || !n.keepsBuilt(app("custom")) || n.keepsBuilt(app("image")) {
		t.Error("keepsBuilt")
	}
}

func TestKeepByRetention(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	times := []time.Time{ // newest first
		at("2026-12-09 15:00"), at("2026-12-09 03:00"), at("2026-12-08 03:00"), at("2026-12-07 03:00"),
		at("2026-12-01 03:00"), at("2026-11-30 03:00"), at("2026-11-15 03:00"), at("2026-10-20 03:00"), at("2026-09-01 03:00"),
	}
	check := func(r Retention, want string) {
		t.Helper()
		got := ""
		for _, k := range keepByRetention(times, r) {
			if k {
				got += "K"
			} else {
				got += "-"
			}
		}
		if got != want {
			t.Errorf("%+v: %s, want %s", r, got, want)
		}
	}
	check(Retention{}, "KKKKKKKKK")
	check(Retention{Last: 2}, "KK-------")
	check(Retention{Daily: 3}, "K-KK-----")
	// weeks: Dec 7-13 (newest Dec 9 15:00), Nov 30-Dec 6 (Dec 1), Nov 9-15 (Nov 15)
	check(Retention{Weekly: 3}, "K---K-K--")
	check(Retention{Monthly: 3}, "K----K-K-")
	check(Retention{Last: 1, Daily: 2, Monthly: 4}, "K-K--K-KK")
	if (Retention{}).Any() || !(Retention{Weekly: 1}).Any() {
		t.Error("Any")
	}
	if s := (Retention{Last: 7, Weekly: 4}).String(); s != "7 newest + 4 weekly" {
		t.Error(s)
	}
}

func TestPlainComposeBuild(t *testing.T) {
	old := buildxDir
	buildxDir = t.TempDir()
	defer func() { buildxDir = old }()
	if err := os.WriteFile(filepath.Join(buildxDir, "bounded"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	yes := []string{
		"docker compose --project-directory . --project-name abc --parallel 1 build --pull --builder bounded",
		"A=1 B=two docker compose -f docker-compose.yaml build",
		"docker-compose build web",
		"docker compose build --builder default",
	}
	no := []string{
		"",
		"sh scripts/use-accepted-images.sh",
		"docker compose build && docker compose push",
		"docker compose build; ./after.sh",
		"docker compose up -d --build",
		"docker compose build --builder missing",
		"docker build -t x .",
		"docker compose build $(cat args)",
	}
	for _, c := range yes {
		if !plainComposeBuild(c) {
			t.Errorf("should be a plain compose build: %q", c)
		}
	}
	for _, c := range no {
		if plainComposeBuild(c) {
			t.Errorf("should not be a plain compose build: %q", c)
		}
	}
}
