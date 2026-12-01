package model

import (
	"slices"
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
)

func volumeContainer() *Container {
	return &Container{Inspect: container.InspectResponse{
		ID: "abc", Name: "/db", Image: "sha256:old",
		Config: &container.Config{Image: "db:latest"},
		HostConfig: &container.HostConfig{
			Binds:  []string{"named:/named", "/host:/bind:ro"},
			Mounts: []mount.Mount{{Type: mount.TypeVolume, Target: "/mnt"}},
		},
		Mounts: []container.MountPoint{
			{Type: mount.TypeVolume, Name: "named", Destination: "/named", RW: true},
			{Type: mount.TypeBind, Source: "/host", Destination: "/bind"},
			{Type: mount.TypeVolume, Name: "anon1", Destination: "/data", RW: true},
			{Type: mount.TypeVolume, Name: "anon2", Destination: "/mnt", RW: true},
			{Type: mount.TypeVolume, Name: "anon3", Destination: "/ro", RW: false},
		},
	}}
}

func TestSnapshotKeepsAnonymousVolumes(t *testing.T) {
	c := volumeContainer()
	hc := c.Snapshot().HostConfig
	want := []string{"named:/named", "/host:/bind:ro", "anon1:/data", "anon3:/ro:ro"}
	if !slices.Equal(hc.Binds, want) {
		t.Errorf("Binds = %v, want %v", hc.Binds, want)
	}
	if len(hc.Mounts) != 1 || hc.Mounts[0].Source != "anon2" {
		t.Errorf("Mounts = %+v, want anon2 as the source", hc.Mounts)
	}
	if len(c.Inspect.HostConfig.Binds) != 2 || c.Inspect.HostConfig.Mounts[0].Source != "" {
		t.Error("the inspected host config must not be modified")
	}
}

func TestAutoRemoveVolumesAreNotPreserved(t *testing.T) {
	c := volumeContainer()
	c.Inspect.HostConfig.AutoRemove = true
	if got := c.Snapshot().HostConfig.Binds; len(got) != 2 {
		t.Errorf("Binds = %v, want only the declared ones", got)
	}
}

func TestWithVolumesOfRepairsOldSnapshots(t *testing.T) {
	old := Snapshot{HostConfig: &container.HostConfig{Binds: []string{"mine:/named"}}}
	got := old.WithVolumesOf(volumeContainer()).HostConfig.Binds
	for _, want := range []string{"mine:/named", "anon1:/data", "anon2:/mnt"} {
		if !slices.Contains(got, want) {
			t.Errorf("Binds = %v, missing %s", got, want)
		}
	}
	if slices.Contains(got, "named:/named") {
		t.Errorf("Binds = %v, the snapshot's own mount must win", got)
	}
	if len(old.HostConfig.Binds) != 1 {
		t.Error("the original snapshot must not be modified")
	}
}
