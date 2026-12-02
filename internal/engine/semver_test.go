package engine

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/state"
)

// semverHarness runs app:1.2.3 under a semver policy against a registry with
// the given tags. Every tag has its own digest, named after it.
func semverHarness(t *testing.T, policy string, tags ...string) *harness {
	t.Helper()
	h := newHarness(t, testContainer("web", "app:1.2.3", "sha256:old", "sha256:1.2.3", map[string]string{"drydock.semver": policy}))
	h.resolver.tags = tags
	h.resolver.resolveFn = func(ref string) (registry.Result, error) {
		_, tag, _ := strings.Cut(ref, ":")
		return registry.Result{Digest: "sha256:" + tag}, nil
	}
	h.docker.pullID = "sha256:pulled"
	return h
}

func TestSemverMovesToNewestAllowedTag(t *testing.T) {
	tags := []string{"latest", "1.2", "1.2.3", "1.2.4", "1.2.10", "1.3.0", "2.0.0", "1.2.11-rc1"}
	for policy, want := range map[string]string{"patch": "app:1.2.10", "minor": "app:1.3.0", "major": "app:2.0.0"} {
		h := semverHarness(t, policy, tags...)
		got := h.run(t, Options{})["web"]
		if got.Status != state.StatusUpdated || got.Message != "moved to tag "+strings.TrimPrefix(want, "app:") {
			t.Errorf("%s: %+v", policy, got)
		}
		if h.docker.lastPull != want || h.docker.lastRecreate.ImageRef != want {
			t.Errorf("%s: pulled %q, recreated with %q, want %q", policy, h.docker.lastPull, h.docker.lastRecreate.ImageRef, want)
		}
	}
}

func TestSemverFallsBackToTheCurrentTag(t *testing.T) {
	h := semverHarness(t, "patch", "1.2.3", "1.3.0")
	if got := h.run(t, Options{})["web"].Status; got != state.StatusUpToDate {
		t.Errorf("nothing newer = %s", got)
	}
	// The current tag was republished.
	h.resolver.resolveFn = func(string) (registry.Result, error) { return registry.Result{Digest: "sha256:rebuilt"}, nil }
	if got := h.run(t, Options{})["web"]; got.Status != state.StatusUpdated || h.docker.lastRecreate.ImageRef != "app:1.2.3" {
		t.Errorf("republished = %+v, recreated with %q", got, h.docker.lastRecreate.ImageRef)
	}
}

func TestSemverSkipsTagsWithoutThePlatform(t *testing.T) {
	h := semverHarness(t, "patch", "1.2.4", "1.2.5")
	h.resolver.resolveFn = func(ref string) (registry.Result, error) {
		return registry.Result{Digest: "sha256:" + ref, MissingPlatform: strings.HasSuffix(ref, "1.2.5")}, nil
	}
	h.run(t, Options{})
	if h.docker.lastRecreate.ImageRef != "app:1.2.4" {
		t.Errorf("recreated with %q", h.docker.lastRecreate.ImageRef)
	}
}

func TestSemverUsesTheUsualSafeguards(t *testing.T) {
	t.Run("pending shows the target", func(t *testing.T) {
		h := semverHarness(t, "patch", "1.2.4")
		got := h.run(t, Options{CheckOnly: true})["web"]
		p, _ := h.store.PendingFor("web")
		if got.Message != "update available (to 1.2.4, check only)" || p.NewImage != "app:1.2.4" || p.NewDigest != "sha256:1.2.4" {
			t.Errorf("outcome = %+v, pending = %+v", got, p)
		}
	})
	t.Run("minimum age", func(t *testing.T) {
		h := semverHarness(t, "patch", "1.2.4")
		h.cfg.MinAge.Duration = time.Hour
		if got := h.run(t, Options{})["web"]; got.Status != state.StatusPending || !strings.Contains(got.Message, "to 1.2.4, too new") {
			t.Errorf("%+v", got)
		}
	})
	t.Run("failed tag is held", func(t *testing.T) {
		h := semverHarness(t, "patch", "1.2.4")
		h.failing("web", errors.New("unhealthy"))
		h.run(t, Options{})
		if got := h.run(t, Options{})["web"]; got.Status != state.StatusPending || h.docker.recreateCalls != 1 {
			t.Errorf("%+v after %d recreates", got, h.docker.recreateCalls)
		}
	})
	t.Run("same image under the new tag still moves", func(t *testing.T) {
		h := semverHarness(t, "patch", "1.2.4")
		h.docker.pullID = "sha256:old"
		if got := h.run(t, Options{})["web"].Status; got != state.StatusUpdated || h.docker.lastRecreate.ImageRef != "app:1.2.4" {
			t.Errorf("status = %s", got)
		}
	})
}

func TestSemverRegistryErrors(t *testing.T) {
	h := semverHarness(t, "patch")
	h.resolver.tagsErr = errors.New("denied")
	if got := h.run(t, Options{})["web"]; got.Status != state.StatusFailed || !strings.Contains(got.Message, "list tags: denied") {
		t.Errorf("%+v", got)
	}
	h = semverHarness(t, "patch", "1.2.4")
	h.resolver.resolveFn = func(string) (registry.Result, error) { return registry.Result{}, errors.New("timeout") }
	if got := h.run(t, Options{})["web"]; got.Status != state.StatusFailed || !strings.Contains(got.Message, "registry check of 1.2.4") {
		t.Errorf("%+v", got)
	}
}

func TestSemverPolicyMustFitTheImage(t *testing.T) {
	for name, c := range map[string]struct{ ref, labels string }{
		"not a version": {"app:latest", ""},
		"digest-pinned": {"app@sha256:abc", ""},
		"no-pull":       {"app:1.2.3", "no-pull"},
		"bad policy":    {"app:1.2.3", "bad"},
	} {
		labels := map[string]string{"drydock.semver": "patch"}
		switch c.labels {
		case "no-pull":
			labels["drydock.no-pull"] = "true"
		case "bad":
			labels["drydock.semver"] = "newest"
		}
		h := newHarness(t, testContainer("web", c.ref, "sha256:old", "sha256:x", labels))
		policies, skipped, err := h.engine.Managed(context.Background())
		if err != nil || len(policies) != 0 || skipped != 1 {
			t.Errorf("%s: managed = %d, skipped = %d", name, len(policies), skipped)
		}
	}
}
