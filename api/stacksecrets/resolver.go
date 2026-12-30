// Package stacksecrets resolves explicitly granted references for Compose services.
package stacksecrets

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices/stacksecret"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

type Scope struct {
	EndpointID int
	StackID    int
	Service    string
}

type config struct {
	ResolverURL    string
	CAFile         string
	SigningKeyFile string
	InitFile       string
	Providers      map[string]struct {
		AccessControl *stacksecret.AccessControl
		Type          string
		Config        json.RawMessage
	}
	Grants []struct {
		Scope
		AllowDeployment bool
		Sources         []string
	}
}

type Resolver struct {
	mu               sync.RWMutex
	configured       map[string]string
	configuredAccess map[string]*stacksecret.AccessControl
	root             *stacksecret.Store
	catalog          catalog
	revision         uint64
	providers        map[string]Provider
	// A present source permits startup. True additionally permits an offline copy.
	grants  map[Scope]map[string]bool
	url     string
	key, ca []byte
	Init    []byte
	live    func(context.Context, Scope, string) bool
}

func strictJSON(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return errors.New("invalid secret provider configuration")
	}
	return nil
}

// Load is opt-in. External credentials are read on demand. The local encryption
// key and resolver signing key must stay stable across restarts.
func Load(file string, db portainer.Connection, live func(context.Context, Scope, string) bool) (*Resolver, error) {
	if file == "" {
		return nil, nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var c config
	if err := strictJSON(raw, &c); err != nil {
		return nil, err
	}
	r := &Resolver{providers: make(map[string]Provider), grants: make(map[Scope]map[string]bool), live: live}
	if c.ResolverURL != "" {
		r.key, err = os.ReadFile(c.SigningKeyFile)
		if err != nil || len(r.key) < 32 {
			return nil, errors.New("startup requires a dedicated signing key of at least 32 bytes")
		}
	}
	r.configured = make(map[string]string)
	r.configuredAccess = make(map[string]*stacksecret.AccessControl)
	for name, entry := range c.Providers {
		if !entry.AccessControl.Valid() {
			return nil, fmt.Errorf("invalid access control for provider %s", name)
		}
		r.configuredAccess[name] = entry.AccessControl
		factory := providers[entry.Type]
		if factory == nil {
			return nil, fmt.Errorf("unknown provider type for %s", name)
		}
		p, err := factory(providerContext{name: name, db: db, signingKey: r.key}, entry.Config)
		if err != nil {
			return nil, fmt.Errorf("provider %s: %w", name, err)
		}
		r.providers[name] = p
		r.configured[name] = entry.Type
	}
	for _, g := range c.Grants {
		if g.EndpointID <= 0 || g.StackID <= 0 || !validService(g.Service) || len(g.Sources) == 0 {
			return nil, errors.New("invalid secret grant scope")
		}
		if r.grants[g.Scope] == nil {
			r.grants[g.Scope] = map[string]bool{}
		}
		for _, source := range g.Sources {
			provider, err := GrantProvider(source)
			if err != nil || r.providers[provider] == nil {
				return nil, errors.New("invalid secret grant reference")
			}
			r.grants[g.Scope][source] = g.AllowDeployment
		}
	}
	if err := r.loadCatalog(); err != nil {
		return nil, err
	}
	if c.InitFile == "" {
		c.InitFile = "/portainer-secret-init"
	}
	r.Init, err = os.ReadFile(c.InitFile)
	if err != nil || !bytes.HasPrefix(r.Init, []byte("\x7fELF")) {
		return nil, errors.New("cannot load Linux portainer-secret-init")
	}
	if c.ResolverURL != "" {
		if err := spec.CheckURL(c.ResolverURL); err != nil {
			return nil, err
		}
		r.url = strings.TrimRight(c.ResolverURL, "/") + spec.Route
		if c.CAFile != "" {
			r.ca, err = os.ReadFile(c.CAFile)
			if err != nil || len(r.ca) == 0 {
				return nil, errors.New("cannot read resolver CA")
			}
			if _, err := spec.Client(r.ca); err != nil {
				return nil, err
			}
		}
	}
	return r, nil
}

// LocalStores exposes only the providers managed by Portainer.
func (r *Resolver) LocalStores() map[string]*stacksecret.Store {
	stores := map[string]*stacksecret.Store{}
	if r != nil {
		r.mu.RLock()
		defer r.mu.RUnlock()
		for name, p := range r.providers {
			if store, ok := p.(*stacksecret.Store); ok {
				stores[name] = store
			}
		}
	}
	return stores
}

type grant struct {
	Scope
	Container string
	Sources   []string
}

func (r *Resolver) authorized(g grant) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.authorizedLocked(g)
}

func (r *Resolver) authorizedLocked(g grant) bool {
	if len(g.Sources) == 0 {
		return false
	}
	for _, src := range g.Sources {
		if !r.fileAllows(g.Scope, src, false) && !r.catalog.allows(g.Scope, src) {
			return false
		}
	}
	return true
}

func (r *Resolver) resolve(ctx context.Context, g grant) ([][]byte, error) {
	r.mu.RLock()
	if !r.authorizedLocked(g) {
		r.mu.RUnlock()
		return nil, errors.New("secret access denied")
	}
	// Never hold the configuration lock across network requests.
	active := maps.Clone(r.providers)
	r.mu.RUnlock()
	values := make([][]byte, len(g.Sources))
	seen := map[string][]byte{}
	total := 0
	for i, src := range g.Sources {
		v, ok := seen[src]
		if !ok {
			ref, err := spec.Parse(src)
			if err != nil {
				return nil, err
			}
			v, err = active[ref.Provider].GetSecret(ctx, ref)
			// Only return fixed, safe error categories to deployment callers.
			switch {
			case errors.Is(err, spec.ErrDenied):
				return nil, spec.ErrDenied
			case errors.Is(err, spec.ErrMissing):
				return nil, spec.ErrMissing
			case err != nil:
				return nil, errProvider
			}
			seen[src] = v
		}
		total += len(v)
		if total > spec.MaxResponse/2 {
			return nil, errors.New("secret payload too large")
		}
		values[i] = v
	}
	return values, nil
}

// Prepare checks all bindings before Compose starts replacing containers.
// A startup credential can only be issued once Docker assigned a container ID.
func (r *Resolver) Prepare(ctx context.Context, scope Scope, p spec.Plan) (func(string) spec.Bootstrap, error) {
	g := grant{Scope: scope}
	for _, b := range p.Bindings {
		g.Sources = append(g.Sources, b.Source)
	}
	if !r.authorized(g) {
		return nil, errors.New("secret provider not configured or access denied")
	}
	boot := spec.Bootstrap{Plan: p}
	if p.Options.Resolve == "deployment" {
		for _, source := range g.Sources {
			if !r.fileAllows(scope, source, true) {
				return nil, errors.New("deployment snapshots are not authorized for this service")
			}
		}
		err := p.Options.Retry(ctx, func(ctx context.Context) error {
			var err error
			boot.Snapshot, err = r.resolve(ctx, g)
			return err
		})
		if err != nil {
			return nil, err
		}
		return func(string) spec.Bootstrap { return boot }, nil
	}
	if r.url == "" {
		return nil, errors.New("startup secret resolver is not configured")
	}
	boot.URL, boot.CA = r.url, r.ca
	return func(id string) spec.Bootstrap {
		claim := g
		claim.Container = id
		data, _ := json.Marshal(claim)
		result := boot
		result.Token = base64.RawURLEncoding.EncodeToString(append(r.sign(data), data...))
		return result
	}, nil
}

func (r *Resolver) sign(data []byte) []byte {
	mac := hmac.New(sha256.New, r.key)
	mac.Write(data)
	return mac.Sum(nil)
}

// ServeHTTP accepts only a signed capability. The caller cannot select a
// provider, target or stack. A removed container or a revoked grant invalidates it.
//
// @id StackSecretResolve
// @summary Resolve the bindings for a running Compose container
// @description Internal HTTPS request from portainer-secret-init. The raw body is the signed credential issued for one container and its exact sources. No admin JWT or API key is accepted as a substitute.
// @description The response contains sensitive base64-encoded values in binding order. Never log the body of either message.
// @tags stack_secret_init
// @schemes https
// @accept application/octet-stream
// @produce json
// @param credential body string true "Raw container credential, up to 128 KiB"
// @success 200 {array} string "Base64-encoded values"
// @failure 400 "Unreadable or oversized credential"
// @failure 403 "Request rejected, grant missing, container unavailable or provider access denied"
// @failure 404 "Secret or version missing"
// @failure 503 "Provider unavailable or resolution failed"
// @router /stack-secrets/resolve [post]
func (r *Resolver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if req.TLS == nil || req.Method != http.MethodPost || r.url == "" || req.Header.Get("Content-Type") != "application/octet-stream" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(req.Context(), 30*time.Second)
	defer cancel()
	raw, err := io.ReadAll(http.MaxBytesReader(w, req.Body, 128<<10))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	data, err := base64.RawURLEncoding.DecodeString(string(raw))
	var g grant
	if err != nil || len(data) <= sha256.Size || !hmac.Equal(data[:sha256.Size], r.sign(data[sha256.Size:])) ||
		json.Unmarshal(data[sha256.Size:], &g) != nil || !r.authorized(g) || !r.live(ctx, g.Scope, g.Container) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	values, err := r.resolve(ctx, g)
	switch {
	case errors.Is(err, spec.ErrDenied):
		w.WriteHeader(http.StatusForbidden)
		return
	case errors.Is(err, spec.ErrMissing):
		w.WriteHeader(http.StatusNotFound)
		return
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(values)
}
