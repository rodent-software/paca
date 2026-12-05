package oci

import (
	"fmt"
	"strings"
	"unicode"
)

// Reference is a parsed OCI image reference:
// [registry/]repository[:tag][@digest].
type Reference struct {
	Registry   string
	Repository string
	Tag        string
	Digest     *Digest
}

// ParseReference parses the same forms the Swift implementation accepts.
func ParseReference(input string) (Reference, error) {
	text := strings.TrimSpace(input)
	if text == "" {
		return Reference{}, fmt.Errorf("empty image reference")
	}
	if strings.Contains(text, "://") {
		return Reference{}, fmt.Errorf("references must not carry a URL scheme: %s", input)
	}
	text = strings.TrimSuffix(text, "/")

	var digest *Digest
	if at := strings.LastIndex(text, "@"); at >= 0 {
		parsed, err := ParseDigest(text[at+1:])
		if err != nil {
			return Reference{}, fmt.Errorf("invalid digest in %s: %w", input, err)
		}
		digest = &parsed
		text = text[:at]
	}

	registry := "docker.io"
	remainder := text
	if slash := strings.Index(text, "/"); slash >= 0 {
		first := text[:slash]
		if first == "localhost" || strings.ContainsAny(first, ".:") {
			registry = first
			remainder = text[slash+1:]
		}
	} else if strings.Contains(text, ".") && !strings.Contains(text, ":") {
		return Reference{}, fmt.Errorf("missing repository in %s", input)
	}

	var tag string
	if colon := strings.LastIndex(remainder, ":"); colon >= 0 {
		candidate := remainder[colon+1:]
		before := remainder[:colon]
		if !strings.Contains(candidate, "/") && !strings.Contains(before, "@") {
			if !validTag(candidate) {
				return Reference{}, fmt.Errorf("invalid tag in %s: %s", input, candidate)
			}
			tag = candidate
			remainder = before
		}
	}

	if remainder == "" {
		return Reference{}, fmt.Errorf("missing repository in %s", input)
	}
	if registry == "docker.io" && !strings.Contains(remainder, "/") {
		remainder = "library/" + remainder
	}
	for _, component := range strings.Split(remainder, "/") {
		if component == "" {
			return Reference{}, fmt.Errorf("empty path component in %s", input)
		}
	}
	if !validRegistry(registry) {
		return Reference{}, fmt.Errorf("invalid registry in %s: %s", input, registry)
	}
	return Reference{Registry: registry, Repository: remainder, Tag: tag, Digest: digest}, nil
}

func validTag(tag string) bool {
	if tag == "" || len(tag) > 128 {
		return false
	}
	for i, r := range tag {
		if i == 0 {
			if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_') {
				return false
			}
			continue
		}
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func validRegistry(registry string) bool {
	if registry == "" || strings.HasPrefix(registry, "-") || strings.HasSuffix(registry, "-") {
		return false
	}
	for _, r := range registry {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == ':' || r == '_') {
			return false
		}
	}
	return true
}

func (r Reference) APIHost() string {
	if r.Registry == "docker.io" {
		return "registry-1.docker.io"
	}
	return r.Registry
}

func (r Reference) ReferenceOrTag() string {
	if r.Digest != nil {
		return r.Digest.String()
	}
	if r.Tag != "" {
		return r.Tag
	}
	return "latest"
}

func (r Reference) String() string {
	var b strings.Builder
	b.WriteString(r.Registry)
	b.WriteString("/")
	b.WriteString(r.Repository)
	if r.Tag != "" {
		b.WriteString(":")
		b.WriteString(r.Tag)
	}
	if r.Digest != nil {
		b.WriteString("@")
		b.WriteString(r.Digest.String())
	}
	return b.String()
}

// DefaultImageName derives a filesystem-safe local name from a reference.
func DefaultImageName(r Reference) string {
	parts := strings.Split(r.Repository, "/")
	last := parts[len(parts)-1]
	if last == "" {
		last = "image"
	}
	suffix := r.Tag
	if suffix == "" && r.Digest != nil {
		suffix = r.Digest.Hex[:12]
	}
	if suffix == "" {
		suffix = "latest"
	}
	name := last + "-" + suffix
	var b strings.Builder
	for _, ch := range name {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') || ch == '.' || ch == '_' || ch == '-' {
			b.WriteRune(ch)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
