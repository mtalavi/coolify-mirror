package engine

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOnCalendarEvery(t *testing.T) {
	for in, want := range map[string]string{
		"15min": "*:0/15:00", "5m": "*:0/5:00", "every 30 min": "*:0/30:00",
		"2h": "0/2:00:00", "1hour": "0/1:00:00", "03:30": "*-*-* 03:30:00",
	} {
		got, err := OnCalendar(in)
		if err != nil || got != want {
			t.Errorf("OnCalendar(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"7min", "5h", "0m", "45m"} {
		if got, err := OnCalendar(bad); err == nil {
			t.Errorf("OnCalendar(%q) = %q, want an error", bad, got)
		}
	}
}

func TestSnapshotSource(t *testing.T) {
	src, id := SplitSnapshot(WithSnapshot("gdrive:coolify", "1a2b3c4d"))
	if src != "gdrive:coolify" || id != "1a2b3c4d" {
		t.Fatalf("got %q %q", src, id)
	}
	if src, id := SplitSnapshot("gdrive:coolify"); src != "gdrive:coolify" || id != "" {
		t.Fatalf("got %q %q", src, id)
	}
	if !IsRepoSource("gdrive:x/host.cmrepo/") || IsRepoSource("gdrive:x") {
		t.Fatal("IsRepoSource")
	}
}

func TestRetentionHourly(t *testing.T) {
	base := time.Date(2026, 12, 9, 12, 0, 0, 0, time.Local)
	var times []time.Time
	for i := 0; i < 40; i++ { // one every 10 minutes, newest first
		times = append(times, base.Add(-time.Duration(i)*10*time.Minute))
	}
	keep := keepByRetention(times, Retention{Last: 2, Hourly: 3})
	n := 0
	for _, k := range keep {
		if k {
			n++
		}
	}
	// the two newest (12:00, 11:50) and the newest of the hours 12, 11, 10
	if n != 3 || !keep[0] || !keep[1] || !keep[7] {
		t.Fatalf("kept %d: %v", n, keep)
	}
}

func TestSyncLog(t *testing.T) {
	dir := t.TempDir()
	tg := &pgTarget{owner: "x", wal: filepath.Join(dir, "wal"), vol: filepath.Join(dir, "vol"), dataDirLocal: filepath.Join(dir, "vol")}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(tg.wal, 0o700))
	must(os.MkdirAll(tg.vol, 0o700))
	must(os.WriteFile(filepath.Join(tg.vol, "backup_label"),
		[]byte("START WAL LOCATION: 0/3000028 (file 000000010000000000000003)\nCHECKPOINT LOCATION: 0/3000060\n"), 0o600))
	for _, n := range []string{"000000010000000000000002", "000000010000000000000003", "000000010000000000000004", "000000010000000000000005.partial"} {
		must(os.WriteFile(filepath.Join(tg.wal, n), []byte(n), 0o600))
	}
	w := &WALCover{Job: "t"}
	must(w.syncLog(tg))
	got := map[string]string{}
	es, _ := os.ReadDir(filepath.Join(tg.vol, "pg_wal"))
	for _, e := range es {
		b, _ := os.ReadFile(filepath.Join(tg.vol, "pg_wal", e.Name()))
		got[e.Name()] = string(b)
	}
	if len(got) != 3 || got["000000010000000000000003"] == "" || got["000000010000000000000005"] != "000000010000000000000005.partial" {
		t.Fatalf("pg_wal holds %v", got)
	}
	// The segment being written is finished and a new one starts.
	must(os.Rename(filepath.Join(tg.wal, "000000010000000000000005.partial"), filepath.Join(tg.wal, "000000010000000000000005")))
	must(os.WriteFile(filepath.Join(tg.wal, "000000010000000000000005"), []byte("full"), 0o600))
	must(os.WriteFile(filepath.Join(tg.wal, "000000010000000000000006.partial"), []byte("p6"), 0o600))
	must(w.syncLog(tg))
	b, _ := os.ReadFile(filepath.Join(tg.vol, "pg_wal", "000000010000000000000005"))
	if string(b) != "full" {
		t.Fatalf("segment 5 = %q", b)
	}
	if !sameFile(filepath.Join(tg.vol, "pg_wal", "000000010000000000000004"), filepath.Join(tg.wal, "000000010000000000000004")) {
		t.Fatal("finished segments should be hard links")
	}
	// Without the segment of the base copy nothing is restorable.
	must(os.Remove(filepath.Join(tg.wal, "000000010000000000000003")))
	if err := w.syncLog(tg); err == nil {
		t.Fatal("want an error when the log does not reach back to the base copy")
	}
}

func TestDirSinkOrder(t *testing.T) {
	d := &dirSink{dir: t.TempDir()}
	if err := d.AddBytes("manifest.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if err := d.AddBytes("db/source.env", []byte("A=1")); err != nil {
		t.Fatal(err)
	}
	if len(d.names) != 2 || d.names[0] != "manifest.json" || d.names[1] != "db/source.env" {
		t.Fatalf("order %v", d.names)
	}
	if b, _ := os.ReadFile(filepath.Join(d.dir, "db", "source.env")); string(b) != "A=1" {
		t.Fatalf("content %q", b)
	}
}
