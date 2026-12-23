package engine

import (
	"reflect"
	"strings"
	"testing"
)

// A database kept running after its image was removed; the image was later put
// back under its name. The backup skipped it, and the restore of the whole
// server failed when it wanted to load that database.
func TestContainerImageRefs(t *testing.T) {
	const id = "sha256:d7d9c4a49632ac1733cd8a27ec3531a11cb9db85b1fd082515eac9fcccb2b9c4"
	for name, c := range map[string]struct {
		shown, configured string
		local             []string
		want              []string
		lost              string
	}{
		"name shown":              {"postgres:18", "postgres:18", []string{"postgres:18"}, []string{"postgres:18"}, ""},
		"name back, old ID gone":  {id, "app-db:coolify", []string{"app-db:coolify"}, []string{"app-db:coolify"}, ""},
		"short ID, name back":     {"d7d9c4a49632", "app-db:coolify", []string{"app-db:coolify"}, []string{"app-db:coolify"}, ""},
		"name moved to new build": {id, "app:latest", []string{id, "app:latest"}, []string{id, "app:latest"}, ""},
		"name gone, ID here":      {id, "app:latest", []string{id}, []string{id}, "app:latest"},
		"both gone":               {id, "app:latest", nil, []string{"app:latest"}, ""},
		"started from an ID":      {id, id, []string{id}, []string{id}, ""},
	} {
		local := map[string]bool{}
		for _, l := range c.local {
			local[l] = true
		}
		got, lost := containerImageRefs(c.shown, func() string { return c.configured }, func(r string) bool { return local[r] })
		if !reflect.DeepEqual(got, c.want) || lost != c.lost {
			t.Errorf("%s: got %v %q, want %v %q", name, got, lost, c.want, c.lost)
		}
	}
}

// The name of a running database was moved to a newer build on the source: the
// image is stored by ID, and the restore must give it that name again.
func TestLoadedNames(t *testing.T) {
	d := "sha256:" + strings.Repeat("051f7b7b", 8)
	lost := map[string]string{"app-db:efff": "sha256:a9ac", "pg:17@" + d: d, "other:1": "sha256:ffff"}
	img := ImageEntry{Refs: []string{"sha256:a9ac", d, "redis@" + d, "web:1"}}
	img.Names = namesOf(lost, img.Refs)
	want := [][3]string{
		{"app-db:efff", "sha256:a9ac", "app-db:efff"},
		{"pg:17@" + d, d, "pg:digest-051f7b7b051f"},
		{"redis@" + d, d, "redis:digest-051f7b7b051f"},
	}
	if got := loadedNames(img); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
