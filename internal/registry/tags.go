package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/distribution/reference"
	"github.com/sasho132/drydock/internal/version"
)

// maxTagPages bounds how many pages of tags are read for one repository.
const maxTagPages = 50

var nextLink = regexp.MustCompile(`<([^>]+)>\s*;\s*rel="?next"?`)

// Tags lists the tags of the repository imageRef belongs to, following the
// registry's pagination.
func (c *Client) Tags(ctx context.Context, imageRef string) ([]string, error) {
	named, err := reference.ParseNormalizedNamed(imageRef)
	if err != nil {
		return nil, fmt.Errorf("parse image reference %q: %w", imageRef, err)
	}
	host := registryHost(named)
	repo := strings.TrimPrefix(named.Name(), reference.Domain(named)+"/")
	scheme := "https"
	if c.plain {
		scheme = "http"
	}
	base, err := url.Parse(fmt.Sprintf("%s://%s/v2/%s/tags/list?n=1000", scheme, host, repo))
	if err != nil {
		return nil, err
	}

	var tags []string
	next := base
	for page := 0; next != nil; page++ {
		if page == maxTagPages {
			return nil, fmt.Errorf("registry %s: %s has more than %d pages of tags", displayHost(host), repo, maxTagPages)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", version.UserAgent())
		resp, err := c.doWithAuth(ctx, req, host, repo)
		if err != nil {
			return nil, err
		}
		var body struct {
			Tags []string `json:"tags"`
		}
		err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&body)
		link := resp.Header.Get("Link")
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("decode tag list of %s: %w", repo, err)
		}
		tags = append(tags, body.Tags...)

		next = nil
		if m := nextLink.FindStringSubmatch(link); m != nil {
			ref, err := url.Parse(m[1])
			if err != nil {
				return nil, fmt.Errorf("registry %s sent an invalid next link %q", displayHost(host), m[1])
			}
			// The link is relative to the registry; never follow it elsewhere.
			next = base.ResolveReference(ref)
			if next.Host != base.Host {
				return nil, fmt.Errorf("registry %s sent a next link to another host", displayHost(host))
			}
		}
	}
	return tags, nil
}
