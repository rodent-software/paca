package artifact

import (
	"fmt"
	"path"
	"strings"
)

// Reference names a Paca image. A reference has a scheme, a name, and either a
// mutable tag or an immutable digest.
//
//	paca://forge.example.com/acme/images/macos:latest
//	paca://forge.example.com/acme/images/macos@sha256:...
//	file:///var/lib/paca/images/macos
type Reference struct {
	Scheme string
	Name   string
	Tag    string
	Digest Digest
}

// ParseReference parses a Paca or local file reference. Bare names are Paca
// references so `paca run base` and `paca build -t base` stay convenient.
func ParseReference(input string) (Reference, error) {
	value := strings.TrimSpace(input)
	if value == "" {
		return Reference{}, fmt.Errorf("empty image reference")
	}
	scheme := "paca"
	rest := value
	if index := strings.Index(value, "://"); index >= 0 {
		scheme = strings.ToLower(value[:index])
		rest = value[index+3:]
	}
	if scheme != "paca" && scheme != "file" {
		return Reference{}, fmt.Errorf("unsupported image reference scheme %q", scheme)
	}
	if rest == "" {
		return Reference{}, fmt.Errorf("image reference %q has no name", input)
	}

	var digest Digest
	if index := strings.LastIndex(rest, "@"); index >= 0 {
		parsed, err := ParseDigest(rest[index+1:])
		if err != nil {
			return Reference{}, fmt.Errorf("invalid reference digest: %w", err)
		}
		digest = parsed
		rest = rest[:index]
	}

	tag := ""
	if scheme == "paca" {
		lastSlash := strings.LastIndex(rest, "/")
		lastColon := strings.LastIndex(rest, ":")
		if lastColon > lastSlash {
			tag = rest[lastColon+1:]
			rest = rest[:lastColon]
			if tag == "" {
				return Reference{}, fmt.Errorf("image reference %q has an empty tag", input)
			}
		}
	}
	if rest == "" {
		return Reference{}, fmt.Errorf("image reference %q has no name", input)
	}
	if err := validateName(scheme, rest); err != nil {
		return Reference{}, err
	}
	return Reference{Scheme: scheme, Name: rest, Tag: tag, Digest: digest}, nil
}

// ValidateName reports whether name is a valid Paca reference name.
func ValidateName(name string) error {
	return validateName("paca", name)
}

func validateName(scheme, name string) error {
	if strings.ContainsAny(name, "\x00\r\n") {
		return fmt.Errorf("image reference name contains a control character")
	}
	if scheme == "file" {
		if !strings.HasPrefix(name, "/") {
			return fmt.Errorf("file image reference %q must be absolute", name)
		}
		return nil
	}
	if strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") {
		return fmt.Errorf("image reference name %q must not start or end with /", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("image reference name %q has an invalid segment", name)
		}
	}
	if path.Clean(name) != name {
		return fmt.Errorf("image reference name %q is not clean", name)
	}
	return nil
}

// String returns the reference in canonical form.
func (r Reference) String() string {
	var builder strings.Builder
	builder.WriteString(r.Scheme)
	builder.WriteString("://")
	builder.WriteString(r.Name)
	if r.Tag != "" {
		builder.WriteString(":")
		builder.WriteString(r.Tag)
	}
	if r.Digest != "" {
		builder.WriteString("@")
		builder.WriteString(r.Digest.String())
	}
	return builder.String()
}

// TagOrLatest returns the tag a resolver should use.
func (r Reference) TagOrLatest() string {
	if r.Tag != "" {
		return r.Tag
	}
	return "latest"
}
