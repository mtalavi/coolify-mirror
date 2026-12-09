package engine

import "testing"

func TestParseImageRef(t *testing.T) {
	cases := map[string]imageRef{
		"nginx":                             {"registry-1.docker.io", "library/nginx", "latest"},
		"nginx:1.27-alpine":                 {"registry-1.docker.io", "library/nginx", "1.27-alpine"},
		"coollabsio/coolify-helper:1.0.19":  {"registry-1.docker.io", "coollabsio/coolify-helper", "1.0.19"},
		"docker.io/library/postgres:16":     {"registry-1.docker.io", "library/postgres", "16"},
		"docker.io/postgres:16":             {"registry-1.docker.io", "library/postgres", "16"},
		"ghcr.io/acme/api:3":                {"ghcr.io", "acme/api", "3"},
		"localhost:5000/shop/web":           {"localhost:5000", "shop/web", "latest"},
		"registry.example.com:443/a/b/c:v1": {"registry.example.com:443", "a/b/c", "v1"},
		"redis@sha256:abc":                  {"registry-1.docker.io", "library/redis", "sha256:abc"},
		"ghcr.io/acme/api:3@sha256:abc":     {"ghcr.io", "acme/api", "sha256:abc"},
		"k8xy12ab_web:0a1b2c":               {"registry-1.docker.io", "library/k8xy12ab_web", "0a1b2c"},
	}
	for ref, want := range cases {
		got, ok := parseImageRef(ref)
		if !ok || got != want {
			t.Errorf("%s: %+v %v, want %+v", ref, got, ok, want)
		}
	}
	for _, bad := range []string{"", "sha256:0123", "Upper/Case:1", "a b"} {
		if _, ok := parseImageRef(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
}
