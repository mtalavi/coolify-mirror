package coolify

import (
	"context"
	"fmt"
	"strings"
)

// AppBuild is what Coolify records about how an application gets its image.
type AppBuild struct {
	UUID        string
	BuildPack   string
	CustomBuild string // the custom compose build command ("" = none)
	ComposeRaw  string
	Compose     string
}

// appBuildColumns are the columns AppBuilds reads. When a Coolify release
// renames or drops one, AppBuilds fails instead of guessing, and the caller
// keeps the images in the backup.
var appBuildColumns = []string{"uuid", "build_pack", "docker_compose_custom_build_command", "docker_compose_raw", "docker_compose"}

// AppBuilds reads how the applications with these uuids are built.
func (in *Instance) AppBuilds(ctx context.Context, uuids []string) ([]AppBuild, error) {
	if len(uuids) == 0 {
		return nil, nil
	}
	cols, err := in.Columns(ctx)
	if err != nil {
		return nil, err
	}
	for _, c := range appBuildColumns {
		if _, ok := cols["applications"][c]; !ok {
			return nil, fmt.Errorf("this Coolify has no applications.%s", c)
		}
	}
	quoted := make([]string, len(uuids))
	for i, u := range uuids {
		quoted[i] = SQLString(u)
	}
	var rows []struct {
		UUID      string  `json:"uuid"`
		BuildPack *string `json:"build_pack"`
		Custom    *string `json:"docker_compose_custom_build_command"`
		Raw       *string `json:"docker_compose_raw"`
		Compose   *string `json:"docker_compose"`
	}
	if err := in.Query(ctx, `SELECT `+strings.Join(appBuildColumns, ", ")+` FROM applications WHERE uuid IN (`+strings.Join(quoted, ",")+`)`, &rows); err != nil {
		return nil, err
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	out := make([]AppBuild, 0, len(rows))
	for _, r := range rows {
		out = append(out, AppBuild{UUID: r.UUID, BuildPack: str(r.BuildPack), CustomBuild: strings.TrimSpace(str(r.Custom)),
			ComposeRaw: str(r.Raw), Compose: str(r.Compose)})
	}
	return out, nil
}
