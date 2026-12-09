package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/coolify"
	"github.com/mtalavi/coolify-mirror/internal/docker"
	"github.com/mtalavi/coolify-mirror/internal/run"
)

// A data backup (--images needed) holds what cannot be had again: the
// records, the secrets, the volumes and the databases. Images are left out
// when the new server gets them on its own - Coolify builds the application
// from Git at the same commit, or pulls the image from its registry - and
// kept only when neither is possible (an image that exists only here, or an
// application built by a custom command that may need this server).

// How a left-out image comes back on the new server.
const (
	LeftGit      = "git"      // Coolify builds it from the repository
	LeftRegistry = "registry" // pulled from its registry
)

// LeftImage is an image a data backup did not store.
type LeftImage struct {
	Ref   string `json:"ref"`
	Owner string `json:"owner,omitempty"` // resource uuid
	How   string `json:"how"`
}

// appBuild is what decides how an application's images come back.
type appBuild struct {
	BuildPack   string
	CustomBuild bool            // a custom build command that is more than a compose build: only this server is known to run it
	Builds      map[string]bool // compose services with a build section
}

// imageNeed decides, image by image, what a data backup keeps.
type imageNeed struct {
	apps     map[string]appBuild // by application uuid
	pullable func(ctx context.Context, ref string) bool
	// hubDown: this server cannot reach Docker Hub, so a build from Git
	// (which pulls base images) would fail on a server like it.
	hubDown bool
}

// decide reports whether the image of a resource's container must be stored,
// and otherwise how it comes back. service is the compose service of the
// container ("" when unknown).
func (n *imageNeed) decide(ctx context.Context, r coolify.Resource, ref, service string) (keep bool, how, why string) {
	if r.Table == "applications" {
		a := n.apps[r.UUID]
		bp := a.BuildPack
		if bp == "" {
			bp = r.BuildPack
		}
		if bp != "dockerimage" {
			switch {
			case a.CustomBuild:
				return true, "", "built by a custom command"
			case n.hubDown:
				return true, "", "this server cannot reach Docker Hub, a build from Git would fail on a server like it"
			case coolifyBuilt(ref, r.UUID), a.Builds[service]:
				return false, LeftGit, ""
			}
		}
	}
	if n.pullable(ctx, ref) {
		return false, LeftRegistry, ""
	}
	return true, "", "not found in a registry"
}

// keepsBuilt reports applications whose built images are stored (also the
// ones of the last deployment when nothing runs now).
func (n *imageNeed) keepsBuilt(r coolify.Resource) bool {
	if r.Table != "applications" {
		return false
	}
	a := n.apps[r.UUID]
	bp := a.BuildPack
	if bp == "" {
		bp = r.BuildPack
	}
	return bp != "dockerimage" && (a.CustomBuild || n.hubDown)
}

var reEnvAssign = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=\S*$`)

// plainComposeBuild reports a custom build command that only builds the
// compose file again ("docker compose … build …", maybe after VAR=value
// settings): Coolify runs it on any server, from Git, like its own build.
// Anything else - a script, several commands - may need this server. A
// builder it names must be defined here: its definition travels with the
// backup.
func plainComposeBuild(cmd string) bool {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" || strings.ContainsAny(cmd, ";|&<>`\n$(") {
		return false
	}
	f := strings.Fields(cmd)
	for len(f) > 0 && reEnvAssign.MatchString(f[0]) {
		f = f[1:]
	}
	switch {
	case len(f) >= 3 && f[0] == "docker" && f[1] == "compose":
		f = f[2:]
	case len(f) >= 2 && f[0] == "docker-compose":
		f = f[1:]
	default:
		return false
	}
	build := false
	for _, t := range f {
		switch t {
		case "build":
			build = true
		case "up", "run", "exec", "push", "pull", "down", "rm":
			return false
		}
	}
	if !build {
		return false
	}
	for _, m := range reBuilder.FindAllStringSubmatch(cmd, -1) {
		if m[1] == "default" {
			continue
		}
		if _, err := os.Stat(filepath.Join(buildxDir, m[1])); err != nil {
			return false
		}
	}
	return true
}

// coolifyBuilt reports the names Coolify gives the images it builds:
// <uuid>:<commit> and <uuid>_<service>:<commit>.
func coolifyBuilt(ref, uuid string) bool {
	repo, _, _ := strings.Cut(ref, ":")
	return uuid != "" && (repo == uuid || strings.HasPrefix(repo, uuid+"_"))
}

var (
	reYAMLKey = regexp.MustCompile(`^( *)(?:"([^"]+)"|'([^']+)'|([A-Za-z0-9_.-]+)) *:(.*)$`)
)

// composeBuilds returns the services of a compose file that have a build
// section. It reads the plain block form compose files are written in; a
// file it cannot follow gives no services (their images are then kept unless
// a registry has them).
func composeBuilds(compose string) map[string]bool {
	out := map[string]bool{}
	inServices := false
	svcIndent, keyIndent := -1, -1
	svc := ""
	for _, line := range strings.Split(strings.ReplaceAll(compose, "\r", ""), "\n") {
		if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		m := reYAMLKey.FindStringSubmatch(line)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent == 0 {
			inServices = m != nil && m[2]+m[3]+m[4] == "services"
			svcIndent, keyIndent, svc = -1, -1, ""
			continue
		}
		if !inServices || m == nil {
			continue
		}
		key := m[2] + m[3] + m[4]
		switch {
		case svcIndent < 0 || indent == svcIndent:
			svcIndent, keyIndent, svc = indent, -1, key
		case indent > svcIndent && (keyIndent < 0 || indent == keyIndent):
			keyIndent = indent
			if key == "build" && svc != "" {
				out[svc] = true
			}
		}
	}
	return out
}

// loadAppBuilds reads how each application is built.
func loadAppBuilds(ctx context.Context, in *coolify.Instance, rs []coolify.Resource) map[string]appBuild {
	out := map[string]appBuild{}
	var uuids []string
	for _, r := range rs {
		if r.Table == "applications" {
			uuids = append(uuids, r.UUID)
		}
	}
	rows, err := in.AppBuilds(ctx, uuids)
	if err != nil {
		run.Logf("data backup: cannot read how the applications are built (their images are kept): %v", err)
		for _, r := range rs {
			if r.Table == "applications" {
				out[r.UUID] = appBuild{BuildPack: r.BuildPack, CustomBuild: true}
			}
		}
		return out
	}
	for _, row := range rows {
		a := appBuild{BuildPack: row.BuildPack, CustomBuild: row.CustomBuild != "" && !plainComposeBuild(row.CustomBuild), Builds: map[string]bool{}}
		for _, c := range []string{row.ComposeRaw, row.Compose} {
			for s := range composeBuilds(c) {
				a.Builds[s] = true
			}
		}
		out[row.UUID] = a
	}
	return out
}

// pullCache remembers the images a registry answered for, so a nightly
// backup does not ask again every night (registries limit anonymous requests).
type pullCache struct {
	path  string
	Seen  map[string]int64 `json:"seen"` // image reference -> unix time of the last answer
	dirty bool
}

const pullCacheTTL = 7 * 24 * time.Hour

func loadPullCache() *pullCache {
	c := &pullCache{path: filepath.Join(HomeDir, "cache", "pullable.json"), Seen: map[string]int64{}}
	if b, err := os.ReadFile(c.path); err == nil {
		_ = json.Unmarshal(b, c)
		if c.Seen == nil {
			c.Seen = map[string]int64{}
		}
	}
	return c
}

func (c *pullCache) save() {
	if !c.dirty {
		return
	}
	for ref, at := range c.Seen {
		if time.Since(time.Unix(at, 0)) > pullCacheTTL {
			delete(c.Seen, ref)
		}
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return
	}
	b, _ := json.Marshal(c)
	_ = os.WriteFile(c.path, b, 0o600)
}

// registryHas reports whether the image can be pulled again: its registry
// is asked for the manifest (with the logins of this server). When the
// registry gives no clear answer, the docker command is asked.
func registryHas(ctx context.Context, ref string) bool {
	if ref == "" || strings.HasPrefix(ref, "sha256:") {
		return false
	}
	if found, known := registryAnswer(ctx, ref); known {
		return found
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	_, err := run.Do(ctx, run.Spec{Name: "docker", Args: []string{"manifest", "inspect", ref}})
	return err == nil
}

// newImageNeed prepares the decisions for the resources of a data backup.
func newImageNeed(ctx context.Context, in *coolify.Instance, rs []coolify.Resource, pr *Progress) (*imageNeed, func()) {
	cache := loadPullCache()
	n := &imageNeed{apps: loadAppBuilds(ctx, in, rs)}
	asked := map[string]bool{}
	n.pullable = func(ctx context.Context, ref string) bool {
		if v, ok := asked[ref]; ok {
			return v
		}
		ok := false
		if at, seen := cache.Seen[ref]; seen && time.Since(time.Unix(at, 0)) < pullCacheTTL {
			ok = true
		} else if registryHas(ctx, ref) {
			ok = true
			cache.Seen[ref] = time.Now().Unix()
			cache.dirty = true
		}
		asked[ref] = ok
		return ok
	}
	builds := false
	for _, a := range n.apps {
		if a.BuildPack != "dockerimage" && !a.CustomBuild {
			builds = true
		}
	}
	if builds && !n.pullable(ctx, hubProbe) {
		n.hubDown = true
		pr.Warn("this server cannot reach Docker Hub: a build from Git would fail on a server like it, so the images of the applications are kept in the backup")
	}
	return n, cache.save
}

// hubProbe is a small official image: when Docker Hub answers for it, builds
// can pull their base images.
const hubProbe = "alpine:latest"

// ImagesLine says what a data backup did with the images ("" for other backups).
func ImagesLine(m *Manifest) string {
	if m == nil || m.Options.Images != ImagesNeeded {
		return ""
	}
	kept, git, reg := 0, 0, 0
	for _, im := range m.Images {
		kept += len(im.Refs)
	}
	for _, l := range m.LeftImages {
		if l.How == LeftGit {
			git++
		} else {
			reg++
		}
	}
	return fmt.Sprintf("Images: %d kept (cannot be built or pulled again), %d left out (%d built from Git by Coolify, %d pulled from their registry)",
		kept, git+reg, git, reg)
}

// leftNotes tells a restore what the data backup left to this server.
func leftNotes(m *Manifest) []string {
	if m == nil || len(m.LeftImages) == 0 {
		return nil
	}
	git, reg := 0, 0
	for _, l := range m.LeftImages {
		if l.How == LeftGit {
			git++
		} else {
			reg++
		}
	}
	var parts []string
	if git > 0 {
		parts = append(parts, fmt.Sprintf("Coolify builds %d image(s) from Git here, at the commit the source ran", git))
	}
	if reg > 0 {
		parts = append(parts, fmt.Sprintf("%d image(s) are pulled from their registry", reg))
	}
	return []string{"a data backup: " + strings.Join(parts, " and ") + " (the first start takes longer)"}
}

// composeServiceOf names the compose service of a container ("" when it has none).
func composeServiceOf(c docker.Container) string {
	if s := c.Label("com.docker.compose.service"); s != "" {
		return stableService(s)
	}
	return ""
}
