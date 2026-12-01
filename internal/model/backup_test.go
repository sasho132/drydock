package model

import (
	"strings"
	"testing"
	"time"
)

func TestBackupNameRoundTrip(t *testing.T) {
	for _, name := range []string{"web", strings.Repeat("a", 80), "x_drydock_backup_y"} {
		now := time.Now()
		b, ok := ParseBackupName(BackupName(name, now))
		if !ok || b.Original != name || b.Legacy || !b.ParkedAt.Equal(now) {
			t.Errorf("round trip of %q = %+v, %v", name, b, ok)
		}
	}
}

func TestParseBackupNameRejectsOthers(t *testing.T) {
	for _, name := range []string{"web", "web_drydock_backup_", "web_drydock_backup_x", "_drydock_backup_1796154179", "web_drydock_backup_12"} {
		if b, ok := ParseBackupName(name); ok {
			t.Errorf("ParseBackupName(%q) = %+v, want no match", name, b)
		}
	}
	if b, ok := ParseBackupName("web_drydock_backup_1796154179"); !ok || !b.Legacy {
		t.Errorf("seconds timestamp should parse as legacy: %+v, %v", b, ok)
	}
}
