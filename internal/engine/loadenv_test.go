package engine

import (
	"reflect"
	"testing"
)

// A database read its password from a file in a second volume. The temporary
// container that loads the dump does not have that volume, so the image
// stopped at once and the restore of the whole server was rolled back.
func TestLoadEnv(t *testing.T) {
	got := loadEnv([]string{
		"POSTGRES_USER=app", "POSTGRES_PASSWORD_FILE=/run/secrets/pg", "POSTGRES_DB_FILE=/run/secrets/db",
		"MYSQL_ROOT_PASSWORD=root", "MYSQL_PASSWORD_FILE=/run/secrets/my", "MARIADB_PASSWORD_HASH_FILE=/x",
		"APP_KEY_FILE=/run/secrets/app", "PGDATA=/var/lib/postgresql/data",
	}, "tmp")
	want := []string{
		"POSTGRES_USER=app", "POSTGRES_PASSWORD=tmp",
		"MYSQL_ROOT_PASSWORD=root", "MYSQL_PASSWORD=tmp",
		"APP_KEY_FILE=/run/secrets/app", "PGDATA=/var/lib/postgresql/data",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
