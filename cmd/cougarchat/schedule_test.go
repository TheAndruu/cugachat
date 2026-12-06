package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNextAt(t *testing.T) {
	loc := time.FixedZone("test", -5*3600)
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, loc) }
	for _, c := range []struct{ now, want time.Time }{
		{at(5, 2, 59), at(5, 3, 0)},
		{at(5, 3, 0), at(6, 3, 0)},
		{at(5, 23, 30), at(6, 3, 0)},
	} {
		if got := nextAt(c.now, 3); !got.Equal(c.want) {
			t.Errorf("nextAt(%v) = %v, want %v", c.now, got, c.want)
		}
	}
}

func TestRecentBackup(t *testing.T) {
	dir := t.TempDir()
	if recentBackup(dir, 20*time.Hour) {
		t.Fatal("no backups yet")
	}
	write := func(t0 time.Time) {
		n := "cougarchat-" + t0.UTC().Format("20060102-150405") + ".db"
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(time.Now().Add(-30 * time.Hour))
	if recentBackup(dir, 20*time.Hour) {
		t.Fatal("30h-old backup counted as recent")
	}
	write(time.Now().Add(-2 * time.Hour))
	if !recentBackup(dir, 20*time.Hour) {
		t.Fatal("2h-old backup not counted as recent")
	}
}
