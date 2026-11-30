package dbx

import (
	"strings"
	"testing"

	"github.com/mtalavi/coolify-mirror/internal/coolify"
)

const svcUUID = "svcuuid00000000000000001"

// exportWithService adds a one-click service with two template revisions
// (Coolify 4.8) to the sample export.
func exportWithService() *Export {
	ex := sampleExport()
	ex.Roots = append(ex.Roots, coolify.Resource{Kind: "service", Table: "services", ID: 20, UUID: svcUUID, Name: "wiki"})
	ex.Tables["services"] = []coolify.Row{{"id": num(20), "uuid": svcUUID, "name": "wiki", "environment_id": num(4), "server_id": num(0),
		"destination_type": coolify.MorphStandaloneDocker, "destination_id": num(0), "docker_compose_raw": "services: {}"}}
	ex.Tables["service_template_revisions"] = []coolify.Row{
		{"id": num(40), "service_id": num(20), "docker_compose_raw": "services:\n  wiki:\n    volumes: ['" + svcUUID + "_data:/data']\n", "template_reference_hash": "h1"},
		{"id": num(41), "service_id": num(20), "docker_compose_raw": "services:\n  wiki: {}\n", "template_reference_hash": "h2"},
	}
	return ex
}

func targetFor(ex *Export, existing map[string]map[string]int64) *TargetState {
	ts := target(existing)
	for table, rows := range ex.Tables {
		if ts.Columns[table] == nil {
			ts.Columns[table] = map[string]string{}
		}
		for _, r := range rows {
			for k := range r {
				ts.Columns[table][k] = "text"
			}
		}
	}
	return ts
}

// The compose before each template update (Coolify's "revert") travels with
// its service, points at the restored service, and stays out when the service
// is skipped.
func TestServiceTemplateRevisionsTravelWithService(t *testing.T) {
	for _, tc := range []struct {
		name     string
		decision Decision
		want     int
	}{{"move", KeepUUID, 2}, {"copy", NewCopy, 2}, {"skip", Skip, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			ex := exportWithService()
			existing := map[string]map[string]int64{}
			if tc.decision != KeepUUID {
				existing["services"] = map[string]int64{svcUUID: 3}
			}
			p, err := BuildPlan(ex, targetFor(ex, existing), func(coolify.Resource) Decision { return tc.decision }, allocator(), fakeEnc)
			if err != nil {
				t.Fatal(err)
			}
			got := 0
			for _, pr := range p.rows {
				if pr.table != "service_template_revisions" {
					continue
				}
				got++
				row, err := p.finalRow(pr)
				if err != nil {
					t.Fatal(err)
				}
				if id, _ := Int64(row["service_id"]); id != p.idMap["services"][20] || id == 20 || id == 3 {
					t.Errorf("revision points at service %v, want the restored %d", row["service_id"], p.idMap["services"][20])
				}
				if _, has := row["uuid"]; has {
					t.Error("revisions have no uuid column")
				}
				raw, _ := row["docker_compose_raw"].(string)
				if tc.decision == NewCopy && strings.Contains(raw, svcUUID) {
					t.Errorf("copied revision still names the original service: %q", raw)
				}
			}
			if got != tc.want {
				t.Fatalf("%d revisions planned, want %d", got, tc.want)
			}
			if tc.want > 0 {
				if _, err := p.SQL(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// coolify.json keys (4.8) are unique per table and environment: a key the
// target environment already uses is cleared instead of failing the import.
func TestConfigKeyClearedWhenTaken(t *testing.T) {
	for _, taken := range []bool{false, true} {
		ex := sampleExport()
		ex.Tables["applications"][0]["config_key"] = "web"
		ex.Tables["standalone_postgresqls"][0]["config_key"] = "web" // another table: no clash
		ts := targetFor(ex, map[string]map[string]int64{"environments": {"envuuid00000000000000001": 55}})
		ts.ConfigKeys = map[string]map[string]bool{"applications": {}}
		if taken {
			ts.ConfigKeys["applications"]["55|web"] = true
		}
		p, err := BuildPlan(ex, ts, func(coolify.Resource) Decision { return KeepUUID }, allocator(), fakeEnc)
		if err != nil {
			t.Fatal(err)
		}
		for _, pr := range p.rows {
			switch pr.table {
			case "applications":
				if got := pr.row["config_key"]; taken != (got == nil) {
					t.Errorf("taken=%v: application config_key=%v", taken, got)
				}
			case "standalone_postgresqls":
				if pr.row["config_key"] != "web" {
					t.Errorf("taken=%v: the database lost its own key", taken)
				}
			}
		}
		noted := strings.Contains(strings.Join(p.Notes, "\n"), "coolify.json key")
		if noted != taken {
			t.Errorf("taken=%v: note=%v (%v)", taken, noted, p.Notes)
		}
		// The planner must not change the target state (it is built again
		// when the decisions change).
		if len(ts.ConfigKeys["applications"]) != map[bool]int{false: 0, true: 1}[taken] {
			t.Errorf("BuildPlan changed TargetState.ConfigKeys: %v", ts.ConfigKeys)
		}
	}
}

// InfluxDB 2 (4.8) is a standalone database like the others: its credentials
// are re-encrypted, both volumes follow a copy and it is restored stopped.
func TestInfluxDBResource(t *testing.T) {
	const influxUUID = "influxuuid00000000000001"
	kind, ok := coolify.DatabaseKindByTable("standalone_influxdbs")
	if !ok || kind.Since != "4.8.0" || coolify.MorphToTable[kind.Morph] != "standalone_influxdbs" || !coolify.OptionalTables["standalone_influxdbs"] {
		t.Fatalf("influxdb kind: %+v", kind)
	}
	ex := sampleExport()
	ex.Roots = append(ex.Roots, coolify.Resource{Kind: "influxdb", Table: "standalone_influxdbs", ID: 6, UUID: influxUUID, Name: "metrics", Status: "running:healthy"})
	ex.Tables["standalone_influxdbs"] = []coolify.Row{{"id": num(6), "uuid": influxUUID, "name": "metrics", "environment_id": num(4),
		"destination_type": coolify.MorphStandaloneDocker, "destination_id": num(0), "status": "running:healthy",
		"influxdb_admin_user": "influx", "influxdb_admin_password": enc("pw"), "influxdb_admin_token": enc("tok"),
		"influxdb_org": "coolify", "influxdb_bucket": "coolify"}}
	for i, name := range []string{"influxdb-data-", "influxdb-config-"} {
		ex.Tables["local_persistent_volumes"] = append(ex.Tables["local_persistent_volumes"], coolify.Row{
			"id": num(70 + i), "uuid": "lpvinflux0000000000000" + itoa(i) + "0", "name": name + influxUUID,
			"resource_type": kind.Morph, "resource_id": num(6)})
	}
	existing := map[string]map[string]int64{"standalone_influxdbs": {influxUUID: 2}}
	p, err := BuildPlan(ex, targetFor(ex, existing), func(coolify.Resource) Decision { return NewCopy }, allocator(), fakeEnc)
	if err != nil {
		t.Fatal(err)
	}
	sql, err := p.SQL()
	if err != nil {
		t.Fatal(err)
	}
	nu := p.Renames[influxUUID]
	for _, want := range []string{`"influxdb_admin_token":"ENC(tok)"`, `"influxdb_admin_password":"ENC(pw)"`,
		"influxdb-data-" + nu, "influxdb-config-" + nu, `"name":"metrics (copy)"`} {
		if nu == "" || !strings.Contains(sql, want) {
			t.Errorf("SQL lacks %s", want)
		}
	}
	for _, pr := range p.rows {
		if pr.table == "standalone_influxdbs" && pr.row["status"] != "exited" {
			t.Errorf("influxdb status %v, want exited", pr.row["status"])
		}
		if pr.table == "local_persistent_volumes" && pr.row["resource_type"] == kind.Morph {
			if id, _ := Int64(pr.row["resource_id"]); id != p.idMap["standalone_influxdbs"][6] {
				t.Errorf("volume %v points at %v", pr.row["name"], pr.row["resource_id"])
			}
		}
	}
}

// An existing Docker volume (4.8: local_persistent_volumes.is_external)
// keeps its exact name, also in a copy: Coolify mounts it by that name.
func TestExternalVolumeKeepsName(t *testing.T) {
	ex := sampleExport()
	ex.Tables["local_persistent_volumes"] = append(ex.Tables["local_persistent_volumes"], coolify.Row{
		"id": num(80), "uuid": "lpvexternal0000000000001", "name": "shared-media", "mount_path": "/media",
		"is_external": true, "resource_type": coolify.MorphApplication, "resource_id": num(7)})
	existing := map[string]map[string]int64{"applications": {"appuuid00000000000000001": 1}}
	p, err := BuildPlan(ex, targetFor(ex, existing), func(coolify.Resource) Decision { return NewCopy }, allocator(), fakeEnc)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, pr := range p.rows {
		if pr.table == "local_persistent_volumes" && pr.oldID == 80 {
			found = true
			row, err := p.finalRow(pr)
			if err != nil {
				t.Fatal(err)
			}
			if row["name"] != "shared-media" || row["is_external"] != true {
				t.Errorf("external volume became %v (external=%v)", row["name"], row["is_external"])
			}
		}
	}
	if !found {
		t.Fatal("external volume row not planned")
	}
}

// Tables only Coolify 4.8 has are not required on older versions, and the
// coolify.json link of an environment is reported instead of being lost silently.
func TestCoolify48Drift(t *testing.T) {
	n := SchemaNeeds()
	for _, tbl := range []string{"standalone_influxdbs", "service_template_revisions"} {
		if _, ok := n[tbl]; ok {
			t.Errorf("%s must be optional", tbl)
		}
		if _, ok := foreignKeys[tbl]; !ok {
			t.Errorf("%s has no reference columns", tbl)
		}
	}
	if !strings.Contains(driftReasons["environment_config_links"], "coolify.json") {
		t.Error("no reason for environment_config_links")
	}
	order := strings.Join(insertOrder, ",")
	if !strings.Contains(order, "services,service_applications,service_databases,service_template_revisions") ||
		!strings.Contains(order, "standalone_influxdbs") {
		t.Errorf("insert order: %s", order)
	}
}
