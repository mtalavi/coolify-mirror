package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mtalavi/coolify-mirror/internal/run"
)

// A registry is asked whether it has an image with a HEAD request for its
// manifest: nothing is downloaded, and Docker Hub does not count HEAD
// requests against its pull limit.

// imageRef is a parsed image reference.
type imageRef struct {
	Registry string // host[:port] the daemon would pull from
	Repo     string // "library/nginx"
	Tag      string // tag, or a sha256: digest
}

// parseImageRef splits an image reference the way Docker does.
func parseImageRef(ref string) (imageRef, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "sha256:") || strings.ContainsAny(ref, " \t") {
		return imageRef{}, false
	}
	out := imageRef{Registry: "registry-1.docker.io", Tag: "latest"}
	name := ref
	if i := strings.Index(name, "@"); i >= 0 {
		out.Tag = name[i+1:]
		name = name[:i]
		if j := strings.LastIndex(name, ":"); j > strings.LastIndex(name, "/") {
			name = name[:j] // name:tag@digest: the digest decides
		}
	} else if j := strings.LastIndex(name, ":"); j > strings.LastIndex(name, "/") {
		out.Tag = name[j+1:]
		name = name[:j]
	}
	first, rest, has := strings.Cut(name, "/")
	if has && (strings.ContainsAny(first, ".:") || first == "localhost") {
		out.Registry, name = first, rest
		if first == "docker.io" || first == "index.docker.io" {
			out.Registry = "registry-1.docker.io"
			if !strings.Contains(name, "/") {
				name = "library/" + name
			}
		}
	} else if !has {
		name = "library/" + name
	}
	if name == "" || out.Tag == "" || name != strings.ToLower(name) {
		return imageRef{}, false
	}
	out.Repo = name
	return out, true
}

// dockerAuth returns the login stored for a registry in the Docker config
// of this user ("" when there is none or it sits in a credential helper).
func dockerAuth(registry string) string {
	dir := os.Getenv("DOCKER_CONFIG")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".docker")
	}
	b, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Auths map[string]struct {
			Auth string `json:"auth"`
		} `json:"auths"`
	}
	if json.Unmarshal(b, &cfg) != nil {
		return ""
	}
	names := []string{registry, "https://" + registry, "https://" + registry + "/v1/", "https://" + registry + "/v2/"}
	if registry == "registry-1.docker.io" {
		names = append(names, "https://index.docker.io/v1/", "index.docker.io", "docker.io")
	}
	for _, n := range names {
		if a, ok := cfg.Auths[n]; ok && a.Auth != "" {
			return a.Auth
		}
	}
	return ""
}

var reAuthParam = regexp.MustCompile(`([a-z_]+)="([^"]*)"`)

const manifestTypes = "application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json"

// registryAnswer asks the registry for the manifest of ref. known is false
// when no clear answer came (network, an unusual registry): the caller then
// asks the docker command.
func registryAnswer(ctx context.Context, ref string) (found, known bool) {
	r, ok := parseImageRef(ref)
	if !ok {
		return false, true
	}
	if found, known = registryAsk(ctx, "https://"+r.Registry, r.Registry, r); known {
		return found, known
	}
	// Docker Hub does not answer from here, but the daemon may pull through
	// a mirror: an image a mirror has can be pulled again.
	if r.Registry == "registry-1.docker.io" {
		for _, m := range hubMirrors(ctx) {
			host := m
			if u, err := url.Parse(m); err == nil && u.Host != "" {
				host = u.Host
			}
			if f, k := registryAsk(ctx, strings.TrimRight(m, "/"), host, r); f && k {
				return true, true
			}
		}
	}
	return false, false
}

var (
	mirrorsOnce sync.Once
	mirrorsList []string
)

// hubMirrors lists the Docker Hub mirrors of the daemon on this server.
func hubMirrors(ctx context.Context) []string {
	mirrorsOnce.Do(func() {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		out, err := run.Output(cctx, "docker", "info", "--format", "{{json .RegistryConfig.Mirrors}}")
		if err == nil {
			_ = json.Unmarshal(out, &mirrorsList)
		}
	})
	return mirrorsList
}

// registryAsk asks one registry (base is its https:// address, host the
// name its login is stored under) for the manifest of r.
func registryAsk(ctx context.Context, base, host string, r imageRef) (found, known bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 25 * time.Second}
	target := base + "/v2/" + r.Repo + "/manifests/" + r.Tag
	head := func(token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", manifestTypes)
		if token != "" {
			req.Header.Set("Authorization", token)
		}
		return client.Do(req)
	}
	basic := dockerAuth(host)
	tokenUsed := false
	resp, err := head("")
	if err != nil {
		return false, false
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		switch {
		case strings.HasPrefix(strings.ToLower(challenge), "bearer"):
			p := map[string]string{}
			for _, m := range reAuthParam.FindAllStringSubmatch(challenge, -1) {
				p[m[1]] = m[2]
			}
			if p["realm"] == "" {
				return false, false
			}
			q := url.Values{}
			if p["service"] != "" {
				q.Set("service", p["service"])
			}
			q.Set("scope", "repository:"+r.Repo+":pull")
			treq, err := http.NewRequestWithContext(ctx, http.MethodGet, p["realm"]+"?"+q.Encode(), nil)
			if err != nil {
				return false, false
			}
			if basic != "" {
				treq.Header.Set("Authorization", "Basic "+basic)
			}
			tresp, err := client.Do(treq)
			if err != nil {
				return false, false
			}
			body, _ := io.ReadAll(io.LimitReader(tresp.Body, 1<<20))
			tresp.Body.Close()
			if tresp.StatusCode != http.StatusOK {
				// No token: a private image without a login here - or a helper holds it.
				return false, basic != "" && validBasic(basic)
			}
			var tok struct {
				Token  string `json:"token"`
				Access string `json:"access_token"`
			}
			if json.Unmarshal(body, &tok) != nil || tok.Token+tok.Access == "" {
				return false, false
			}
			t := tok.Token
			if t == "" {
				t = tok.Access
			}
			if resp, err = head("Bearer " + t); err != nil {
				return false, false
			}
			resp.Body.Close()
			tokenUsed = true
		case basic != "":
			if resp, err = head("Basic " + basic); err != nil {
				return false, false
			}
			resp.Body.Close()
		default:
			return false, false
		}
	}
	switch resp.StatusCode {
	case http.StatusOK:
		return true, true
	case http.StatusNotFound:
		return false, true
	case http.StatusUnauthorized, http.StatusForbidden:
		// Refused with the registry's own token (no such image, or a private
		// one without a login here) or with the stored login: it cannot be
		// pulled from this server as it is, so it is kept.
		return false, tokenUsed || basic != ""
	}
	return false, false
}

func validBasic(b string) bool {
	d, err := base64.StdEncoding.DecodeString(b)
	return err == nil && strings.Contains(string(d), ":")
}
