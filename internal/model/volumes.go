package model

import (
	"path"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
)

// preserveVolumes makes hc reuse the volumes that are mounted in c. Anonymous
// volumes appear only in the inspect mounts, never in HostConfig.Binds, so
// without this a recreated container silently starts with empty ones.
//
// Destinations hc already mounts are left alone. --rm containers are skipped:
// the daemon deletes their anonymous volumes as soon as they stop.
func (c *Container) preserveVolumes(hc *container.HostConfig) {
	if hc == nil || c.AutoRemove() {
		return
	}
	taken := make(map[string]bool)
	for _, b := range hc.Binds {
		if parts := strings.Split(b, ":"); len(parts) >= 2 {
			taken[path.Clean(parts[1])] = true
		}
	}
	for dst := range hc.Tmpfs {
		taken[path.Clean(dst)] = true
	}
	anonymous := make(map[string]int)
	for i, m := range hc.Mounts {
		dst := path.Clean(m.Target)
		taken[dst] = true
		if m.Type == mount.TypeVolume && m.Source == "" {
			anonymous[dst] = i
		}
	}
	for _, m := range c.Inspect.Mounts {
		if m.Type != mount.TypeVolume || m.Name == "" {
			continue
		}
		dst := path.Clean(m.Destination)
		if i, ok := anonymous[dst]; ok {
			hc.Mounts[i].Source = m.Name
			continue
		}
		if taken[dst] {
			continue
		}
		bind := m.Name + ":" + m.Destination
		if !m.RW {
			bind += ":ro"
		}
		hc.Binds = append(hc.Binds, bind)
		taken[dst] = true
	}
}

// WithVolumesOf returns a copy of the snapshot that also mounts current's
// volumes wherever the snapshot mounts nothing itself. Snapshots written by
// older versions do not name anonymous volumes; rolling back to one must not
// detach the data.
func (s Snapshot) WithVolumesOf(current *Container) Snapshot {
	out := s
	out.HostConfig = clone(s.HostConfig)
	current.preserveVolumes(out.HostConfig)
	return out
}
