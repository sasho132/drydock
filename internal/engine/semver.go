package engine

import (
	"context"
	"fmt"

	"github.com/distribution/reference"
	"github.com/sasho132/drydock/internal/policy"
	"github.com/sasho132/drydock/internal/registry"
	"github.com/sasho132/drydock/internal/semver"
)

// maxTagTries bounds how many newer tags are resolved in one check, for tags
// that turn out to lack the container's platform.
const maxTagTries = 3

// newerTag looks for the newest tag p's semver policy allows. It returns
// false when there is none, and the container then follows its own tag.
func (e *Engine) newerTag(ctx context.Context, p policy.Policy, platform registry.Platform) (candidate, bool, error) {
	c := p.Container
	current, ok := semver.Parse(c.Tag())
	if !ok { // policy.Resolve rejects this
		return candidate{}, false, nil
	}
	tags, err := e.resolver.Tags(ctx, c.ImageRef())
	if err != nil {
		return candidate{}, false, fmt.Errorf("registry check: list tags: %w", err)
	}
	tried := 0
	for _, v := range semver.Candidates(p.Semver, current, tags) {
		if tried == maxTagTries {
			break
		}
		tried++
		ref, err := withTag(c.ImageRef(), v.Tag)
		if err != nil {
			return candidate{}, false, err
		}
		remote, err := e.resolver.Resolve(ctx, ref, platform)
		if err != nil {
			return candidate{}, false, fmt.Errorf("registry check of %s: %w", v.Tag, err)
		}
		if remote.MissingPlatform {
			e.log.Debug("newer tag has no image for this platform", "container", c.Name(), "tag", v.Tag)
			continue
		}
		return candidate{remote: remote, ref: ref, tag: v.Tag}, true, nil
	}
	return candidate{}, false, nil
}

// withTag returns ref with its tag replaced, in the short form Docker shows.
func withTag(ref, tag string) (string, error) {
	named, err := reference.ParseNormalizedNamed(ref)
	if err != nil {
		return "", fmt.Errorf("parse image reference %q: %w", ref, err)
	}
	tagged, err := reference.WithTag(reference.TrimNamed(named), tag)
	if err != nil {
		return "", err
	}
	return reference.FamiliarString(tagged), nil
}
