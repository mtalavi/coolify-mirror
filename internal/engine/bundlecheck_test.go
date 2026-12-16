package engine

import (
	"strings"
	"testing"
)

func TestSplitBundleErrors(t *testing.T) {
	bundle := []byte(`{"s3_storages":[{"name":"minio","endpoint":"http://10.0.0.5:9000"},{"name":"old","endpoint":"https://s3.gone.test"}]}`)
	// The texts of Coolify 4.7.11.
	private := "s3_storages.0: The endpoint points to a local or private address that is not allowed. Configure allowed internal targets: http://localhost/settings/advanced#endpoint-section"
	unresolved := "s3_storages.1: The endpoint host could not be resolved."
	for _, e := range []string{
		"s3_storages.0: The endpoint must not point to link-local addresses.",
		"s3_storages.0: The endpoint must use the http or https scheme.",
		"s3_storages.0: The bucket is not a valid bucket name.",
		"The projects.0.environments.0.applications.0.fqdn field format is invalid.",
		"The webhook points to a local or private address that is not allowed.",
	} {
		b, p, u := splitBundleErrors([]string{private, e, unresolved}, bundle)
		if len(b) != 1 || b[0] != e {
			t.Errorf("%q must block the restore, got %q", e, b)
		}
		if len(p) != 1 || !strings.Contains(p[0], `"minio" (http://10.0.0.5:9000)`) {
			t.Errorf("private storage: %q", p)
		}
		if len(u) != 1 || !strings.Contains(u[0], `"old" (https://s3.gone.test)`) {
			t.Errorf("unresolved storage: %q", u)
		}
	}
	if _, p, _ := splitBundleErrors([]string{strings.Replace(private, ".0:", ".7:", 1)}, bundle); len(p) != 1 || !strings.Contains(p[0], "backup storage 8") {
		t.Errorf("storage outside the bundle: %q", p)
	}
}
