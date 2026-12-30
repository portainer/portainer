// Package stacksecrets defines the wire format shared by Portainer and the
// small Linux entrypoint. Keep this package independent of the Docker SDK.
package stacksecrets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	BindingsKey = "x-portainer-secrets"
	OptionsKey  = "x-portainer-secret-options"
	Directory   = "/.portainer-init"
	Files       = "/run/secrets"
	Route       = "/api/stack-secrets/resolve"
	MaxResponse = 2 << 20
)

type Binding struct {
	Source string
	Target string
	Type   string
}

type Options struct {
	Resolve   string
	Timeout   string
	Retries   int
	OnFailure string
}

type Plan struct {
	Bindings []Binding
	Options  Options
}

// Bootstrap is delivered only through the per-container volume, never through
// Docker environment, labels, arguments, or the stack representation.
type Bootstrap struct {
	Plan     Plan
	URL      string
	CA       []byte
	Token    string
	Snapshot [][]byte
}

type Reference struct {
	Provider, Path, Key, Version string
}

// HasBindings lets other deployment engines reject extensions they would
// otherwise silently ignore.
func HasBindings(model map[string]any) bool {
	services, _ := model["services"].(map[string]any)
	for _, raw := range services {
		service, _ := raw.(map[string]any)
		if _, ok := service[BindingsKey]; ok {
			return true
		}
	}
	_, ok := model[BindingsKey]
	return ok
}

var (
	segment = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
	envName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

func Parse(source string) (Reference, error) {
	u, err := url.Parse(source)
	if err != nil || len(source) > 1024 || !strings.HasPrefix(source, "secret://") || !segment.MatchString(u.Host) || u.User != nil || strings.ContainsAny(source, "%#") {
		return Reference{}, errors.New("invalid secret reference")
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	for _, s := range parts {
		if !segment.MatchString(s) {
			return Reference{}, errors.New("invalid secret path")
		}
	}
	version := u.Query().Get("version")
	if (u.RawQuery != "" || u.ForceQuery) && (!segment.MatchString(version) || u.RawQuery != "version="+version) {
		return Reference{}, errors.New("invalid secret version")
	}
	return Reference{Provider: u.Host, Path: path.Dir(u.Path), Key: path.Base(u.Path), Version: version}, nil
}

func decode(value any, out any) error {
	data, err := json.Marshal(value)
	if err != nil || value == nil {
		return errors.New("invalid secret extension")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return errors.New("invalid secret extension fields")
	}
	return nil
}

// ParsePlan accepts both the environment shorthand and explicit file/env bindings.
func ParsePlan(value any, options ...any) (Plan, error) {
	p := Plan{Options: Options{Resolve: "startup", Timeout: "30s", Retries: 5, OnFailure: "abort"}}
	for _, v := range options {
		if v != nil {
			if err := decode(v, &p.Options); err != nil {
				return Plan{}, err
			}
		}
	}
	o := p.Options
	t, err := time.ParseDuration(o.Timeout)
	if err != nil || t < time.Second || t > 2*time.Minute || o.Retries < 0 || o.Retries > 10 || o.OnFailure != "abort" || (o.Resolve != "startup" && o.Resolve != "deployment") {
		return Plan{}, errors.New("invalid secret resolution options")
	}
	var shorthand map[string]string
	if decode(value, &shorthand) == nil {
		for k, v := range shorthand {
			p.Bindings = append(p.Bindings, Binding{Source: v, Target: k, Type: "environment"})
		}
		slices.SortFunc(p.Bindings, func(a, b Binding) int { return strings.Compare(a.Target, b.Target) })
	} else if err := decode(value, &p.Bindings); err != nil {
		return Plan{}, err
	}
	if len(p.Bindings) == 0 || len(p.Bindings) > 64 {
		return Plan{}, errors.New("expected 1 to 64 secret bindings")
	}
	seen := map[string]bool{}
	for _, b := range p.Bindings {
		if _, err := Parse(b.Source); err != nil {
			return Plan{}, err
		}
		if seen[b.Target] {
			return Plan{}, errors.New("duplicate secret target")
		}
		seen[b.Target] = true
		switch b.Type {
		case "environment":
			if !envName.MatchString(b.Target) {
				return Plan{}, errors.New("invalid secret variable name")
			}
		case "file":
			if b.Target != Files+"/"+path.Base(b.Target) || !segment.MatchString(path.Base(b.Target)) {
				return Plan{}, fmt.Errorf("file secrets must be direct children of %s", Files)
			}
		default:
			return Plan{}, errors.New("unknown secret target type")
		}
	}
	return p, nil
}

// Retry applies one overall timeout, including all attempts and backoff.
func (o Options) Retry(ctx context.Context, run func(context.Context) error) error {
	timeout, _ := time.ParseDuration(o.Timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for n := 0; ; n++ {
		err := run(ctx)
		if err == nil || n >= o.Retries {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second << min(n, 2)):
		}
	}
}
