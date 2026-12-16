package engine

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Since 4.7.11 Coolify's bundle validation also checks whether it would
// connect to each backup storage of the bundle: not when the address is
// private and not allowed in its settings, or when the host name does not
// resolve. That says nothing about the backup. The storage records are
// restored as they were, and Coolify itself keeps refusing the connection
// until the address is allowed or resolves - so it is a thing to fix after
// the move, not a reason to refuse the move. Every other objection to a
// storage (a malformed endpoint or bucket name, a link-local or cloud
// metadata address) still stops the restore.

var reStorageError = regexp.MustCompile(`^s3_storages\.(\d+): (.*)$`)

// splitBundleErrors separates the objections that forbid a restore from the
// backup storages Coolify would not connect to from this server: private ones
// and ones whose name does not resolve.
func splitBundleErrors(errs []string, bundle []byte) (blocking, private, unresolved []string) {
	for _, e := range errs {
		m := reStorageError.FindStringSubmatch(e)
		if m == nil {
			blocking = append(blocking, e)
			continue
		}
		i, _ := strconv.Atoi(m[1])
		switch {
		case strings.Contains(m[2], "points to a local or private address"):
			private = append(private, fmt.Sprintf("%s has a private address - allow it here first (Coolify > Settings > Advanced, "+
				"allowed internal hosts), or Coolify refuses to connect to it and the backups that go there fail", bundleStorage(bundle, i)))
		case strings.Contains(m[2], "could not be resolved"):
			unresolved = append(unresolved, fmt.Sprintf("the host name of %s does not resolve on this server - Coolify cannot connect to it, "+
				"and the backups that go there fail, until it does", bundleStorage(bundle, i)))
		default:
			blocking = append(blocking, e)
		}
	}
	return blocking, private, unresolved
}

// bundleStorage names storage i of a transfer bundle for a message.
func bundleStorage(bundle []byte, i int) string {
	var b struct {
		Storages []struct {
			Name     string `json:"name"`
			Endpoint string `json:"endpoint"`
		} `json:"s3_storages"`
	}
	if json.Unmarshal(bundle, &b) != nil || i >= len(b.Storages) {
		return fmt.Sprintf("backup storage %d", i+1)
	}
	return fmt.Sprintf("backup storage %q (%s)", b.Storages[i].Name, b.Storages[i].Endpoint)
}
