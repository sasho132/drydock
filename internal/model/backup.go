package model

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const backupMarker = "_drydock_backup_"

// BackupName is the name a container is parked under while its replacement is
// verified. The full original name is kept so an interrupted update can be
// recovered.
func BackupName(name string, t time.Time) string {
	return fmt.Sprintf("%s%s%d", name, backupMarker, t.UnixNano())
}

// Backup describes a parked container, decoded from its name.
type Backup struct {
	// Original is the name the container had before it was parked.
	Original string
	ParkedAt time.Time
	// Legacy marks a backup left by an older release. Its age and purpose are
	// unknown and Original may be cut short, so it is never touched
	// automatically.
	Legacy bool
}

// ParseBackupName decodes a name produced by BackupName or an older release.
func ParseBackupName(name string) (Backup, bool) {
	i := strings.LastIndex(name, backupMarker)
	if i <= 0 {
		return Backup{}, false
	}
	stamp := name[i+len(backupMarker):]
	n, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || n <= 0 {
		return Backup{}, false
	}
	b := Backup{Original: name[:i]}
	switch len(stamp) {
	case 10:
		b.ParkedAt = time.Unix(n, 0)
		b.Legacy = true
	case 19:
		b.ParkedAt = time.Unix(0, n)
	default:
		return Backup{}, false
	}
	return b, true
}
