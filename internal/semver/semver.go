// Package semver compares the version-like tags container images use, such as
// "16.4.1", "v1.2", or "1.25.3-alpine".
package semver

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Policy is how far an update may move a version.
type Policy string

const (
	// Patch allows only the third number to change: 16.4.1 to 16.4.2.
	Patch Policy = "patch"
	// Minor keeps the first number: 16.4.1 to 16.5.0.
	Minor Policy = "minor"
	// Major allows any newer version: 16.4.1 to 17.0.0.
	Major Policy = "major"
)

// ParsePolicy reads a policy name.
func ParsePolicy(s string) (Policy, error) {
	switch p := Policy(strings.ToLower(strings.TrimSpace(s))); p {
	case Patch, Minor, Major:
		return p, nil
	}
	return "", fmt.Errorf("unknown semver policy %q (use patch, minor or major)", s)
}

// Version is a parsed tag: one to three numbers, an optional "v" prefix, and
// an optional suffix such as "-alpine".
type Version struct {
	Tag    string
	nums   []int
	prefix string
	suffix string
}

var pattern = regexp.MustCompile(`^(v?)(\d{1,9})(?:\.(\d{1,9}))?(?:\.(\d{1,9}))?(-[0-9A-Za-z.-]+)?$`)

// Parse reads a tag. It fails for tags such as "latest" or a date.
func Parse(tag string) (Version, bool) {
	m := pattern.FindStringSubmatch(tag)
	if m == nil {
		return Version{}, false
	}
	v := Version{Tag: tag, prefix: m[1], suffix: m[5]}
	for _, s := range m[2:5] {
		if s == "" {
			break
		}
		n, _ := strconv.Atoi(s)
		v.nums = append(v.nums, n)
	}
	return v, true
}

// Compare orders versions of the same shape by their numbers.
func (v Version) Compare(o Version) int { return slices.Compare(v.nums, o.nums) }

// sameShape reports whether o can replace v: the same prefix, suffix, and
// number of parts. "16.4" never becomes "16.4.1", and "1.2" never "1.3-rc1".
func (v Version) sameShape(o Version) bool {
	return v.prefix == o.prefix && v.suffix == o.suffix && len(v.nums) == len(o.nums)
}

// Allows reports whether policy p permits moving from v to o.
func (p Policy) Allows(v, o Version) bool {
	if !v.sameShape(o) || o.Compare(v) <= 0 {
		return false
	}
	// The numbers before the one the policy may change must stay. A tag too
	// short to contain that number never moves: "16.4" already receives
	// patch releases under its own name.
	keep := map[Policy]int{Patch: 2, Minor: 1, Major: 0}[p]
	return keep < len(v.nums) && slices.Equal(v.nums[:keep], o.nums[:keep])
}

// Candidates returns the tags policy p permits moving to from current, newest
// first.
func Candidates(p Policy, current Version, tags []string) []Version {
	var out []Version
	for _, tag := range tags {
		if v, ok := Parse(tag); ok && p.Allows(current, v) {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b Version) int { return cmp.Or(b.Compare(a), strings.Compare(a.Tag, b.Tag)) })
	return out
}
