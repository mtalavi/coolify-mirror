package engine

import (
	"strings"
	"testing"
)

func TestPinnedName(t *testing.T) {
	hex := strings.Repeat("051f7b7b", 8)
	d := "sha256:" + hex
	for ref, want := range map[string]string{
		"postgres:17-bookworm@" + d:          "postgres:digest-051f7b7b051f",
		"postgres@" + d:                      "postgres:digest-051f7b7b051f",
		"registry.test:5000/team/api@" + d:   "registry.test:5000/team/api:digest-051f7b7b051f",
		"registry.test:5000/team/api:3@" + d: "registry.test:5000/team/api:digest-051f7b7b051f",
	} {
		digest, name, ok := pinnedName(ref)
		if !ok || digest != d || name != want {
			t.Errorf("pinnedName(%q) = %q, %q, %v; want %q", ref, digest, name, ok, want)
		}
	}
	for _, ref := range []string{"postgres:17", d, "@" + d, "postgres@sha256:051f", "registry.test:5000/api", ""} {
		if _, name, ok := pinnedName(ref); ok {
			t.Errorf("pinnedName(%q) = %q, want none", ref, name)
		}
	}
}
