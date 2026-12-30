package stacksecrets

import (
	"errors"
	"path"
	"strings"

	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

// GrantProvider validates a grant pattern without extending the syntax of
// concrete references used for provider reads, Compose or container tokens.
func GrantProvider(source string) (string, error) {
	addr, version, _ := strings.Cut(source, "?")
	provider, _, _ := strings.Cut(strings.TrimPrefix(addr, "secret://"), "/")
	if strings.Contains(provider, "*") || strings.Contains(version, "*") || strings.Contains(addr, "**") {
		return "", errors.New("wildcards are limited to individual secret path segments")
	}
	ref, err := spec.Parse(strings.ReplaceAll(source, "*", "x"))
	return ref.Provider, err
}

func validService(service string) bool {
	return strings.TrimSpace(service) != "" && len(service) <= 256 &&
		(!strings.Contains(service, "*") || (!strings.ContainsAny(service, "/?[]\\") && !strings.Contains(service, "**")))
}

// Only * is a metacharacter. path.Match keeps it within a single segment.
func matches(pattern, value string) bool {
	if !strings.Contains(pattern, "*") {
		return pattern == value
	}
	ok, err := path.Match(pattern, value)
	return err == nil && ok
}

// CoversSecret includes all versions when reserving a previously granted name.
func (a Access) CoversSecret(name string) bool {
	addr, _, _ := strings.Cut(a.Source, "?")
	return matches(addr, name)
}

func (a Access) allows(scope Scope, source string) bool {
	if a.EndpointID != scope.EndpointID || a.StackID != scope.StackID || !matches(a.Service, scope.Service) {
		return false
	}
	name, version, _ := strings.Cut(source, "?")
	_, grantedVersion, _ := strings.Cut(a.Source, "?")
	return grantedVersion == version && a.CoversSecret(name)
}

// Server-defined rules are immutable after loading. Only an explicit
// allowDeployment rule may authorize a snapshot, even for overlapping grants.
func (r *Resolver) fileAllows(scope Scope, source string, deployment bool) bool {
	for s, sources := range r.grants {
		if s.EndpointID != scope.EndpointID || s.StackID != scope.StackID {
			continue
		}
		for pattern, offline := range sources {
			a := Access{s.EndpointID, s.StackID, s.Service, pattern}
			if (!deployment || offline) && a.allows(scope, source) {
				return true
			}
		}
	}
	return false
}
