package stacksecrets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/dataservices/stacksecret"
	spec "github.com/portainer/portainer/pkg/stacksecrets"
)

type Provider interface {
	GetSecret(context.Context, spec.Reference) ([]byte, error)
}

type providerContext struct {
	name       string
	db         portainer.Connection
	signingKey []byte
}

var providers = map[string]func(providerContext, json.RawMessage) (Provider, error){
	"portainer": newPortainer,
	"infisical": newInfisical,
	"vault":     newVault,
}

func newPortainer(ctx providerContext, raw json.RawMessage) (Provider, error) {
	var cfg struct{ KeyFile string }
	if strictJSON(raw, &cfg) != nil || cfg.KeyFile == "" {
		return nil, errors.New("Portainer provider requires keyFile")
	}
	key, err := os.ReadFile(cfg.KeyFile)
	if err != nil {
		return nil, errors.New("cannot read Portainer provider key")
	}
	defer clear(key)
	if bytes.Equal(key, ctx.signingKey) {
		return nil, errors.New("use a separate provider key and signing key")
	}
	return stacksecret.New(ctx.db, ctx.name, key)
}

type common struct {
	URL               string
	BasePath          string
	CAFile            string
	client            *http.Client
	managedCredential string
	caPEM             string
}

func (p *common) init() error {
	p.URL = strings.TrimRight(p.URL, "/")
	if err := spec.CheckURL(p.URL); err != nil {
		return err
	}
	ca := []byte(p.caPEM)
	var err error
	if p.CAFile != "" {
		ca, err = os.ReadFile(p.CAFile)
		if err != nil || len(ca) == 0 {
			return errors.New("cannot read provider CA")
		}
	}
	p.client, err = spec.Client(ca)
	return err
}

var errProvider = errors.New("secret provider request failed")

// Do not propagate URLs, provider response bodies or credentials in errors.
func (p *common) request(ctx context.Context, route string, form url.Values, headers map[string]string, out any) error {
	method := http.MethodGet
	var body io.Reader
	if form != nil {
		method = http.MethodPost
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, method, p.URL+route, body)
	if err != nil {
		return errProvider
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return errProvider
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return spec.ErrDenied
	case http.StatusNotFound:
		if method == http.MethodGet {
			return spec.ErrMissing
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, spec.MaxResponse+1))
	if resp.StatusCode != http.StatusOK || err != nil || len(data) > spec.MaxResponse || json.Unmarshal(data, out) != nil {
		return errProvider
	}
	return nil
}

func (p *common) credential(file string) (string, error) {
	if p.managedCredential != "" {
		return p.managedCredential, nil
	}
	b, err := os.ReadFile(file)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return "", errors.New("cannot read provider credential")
	}
	return string(bytes.TrimSpace(b)), nil
}

type infisical struct {
	common
	ProjectID        string
	Environment      string
	ClientID         string
	ClientSecretFile string
}

func newInfisical(_ providerContext, raw json.RawMessage) (Provider, error) {
	var p infisical
	if strictJSON(raw, &p) != nil || p.ClientID == "" || p.ClientSecretFile == "" || p.ProjectID == "" || p.Environment == "" {
		return nil, errors.New("invalid Infisical configuration")
	}
	return &p, p.init()
}

func (p *infisical) GetSecret(ctx context.Context, r spec.Reference) ([]byte, error) {
	secret, err := p.credential(p.ClientSecretFile)
	if err != nil {
		return nil, err
	}
	var login struct{ AccessToken string }
	form := url.Values{"clientId": {p.ClientID}, "clientSecret": {secret}}
	if err := p.request(ctx, "/api/v1/auth/universal-auth/login", form, nil, &login); err != nil {
		return nil, err
	}
	if login.AccessToken == "" {
		return nil, errProvider
	}
	q := url.Values{"projectId": {p.ProjectID}, "environment": {p.Environment}, "secretPath": {path.Join("/", p.BasePath, r.Path)}, "type": {"shared"}, "expandSecretReferences": {"false"}, "includeImports": {"false"}, "viewSecretValue": {"true"}}
	if err := addVersion(q, r.Version); err != nil {
		return nil, err
	}
	var response struct {
		Secret struct {
			SecretValue       *string
			SecretValueHidden bool
		}
	}
	headers := map[string]string{"Authorization": "Bearer " + login.AccessToken}
	if err := p.request(ctx, "/api/v4/secrets/"+r.Key+"?"+q.Encode(), nil, headers, &response); err != nil {
		return nil, err
	}
	if response.Secret.SecretValueHidden {
		return nil, spec.ErrDenied
	}
	if response.Secret.SecretValue == nil {
		return nil, errProvider
	}
	return []byte(*response.Secret.SecretValue), nil
}

func addVersion(q url.Values, v string) error {
	if v != "" && v != "latest" {
		if n, err := strconv.Atoi(v); err != nil || n < 1 {
			return errors.New("invalid secret version")
		}
		q.Set("version", v)
	}
	return nil
}

type vault struct {
	common
	Mount     string
	TokenFile string
}

func newVault(_ providerContext, raw json.RawMessage) (Provider, error) {
	var p vault
	if strictJSON(raw, &p) != nil || p.TokenFile == "" || p.Mount == "" {
		return nil, errors.New("invalid Vault configuration")
	}
	return &p, p.init()
}

// Vault KV v2 stores a map at the path. The final URI segment selects a field.
func (p *vault) GetSecret(ctx context.Context, r spec.Reference) ([]byte, error) {
	token, err := p.credential(p.TokenFile)
	if err != nil {
		return nil, err
	}
	route := path.Join("/v1", p.Mount, "data", p.BasePath, r.Path)
	q := url.Values{}
	if err := addVersion(q, r.Version); err != nil {
		return nil, err
	}
	if len(q) > 0 {
		route += "?" + q.Encode()
	}
	var response struct{ Data struct{ Data map[string]any } }
	if err := p.request(ctx, route, nil, map[string]string{"X-Vault-Token": token}, &response); err != nil {
		return nil, err
	}
	if _, ok := response.Data.Data[r.Key]; !ok {
		return nil, spec.ErrMissing
	}
	value, ok := response.Data.Data[r.Key].(string)
	if !ok {
		return nil, errProvider
	}
	return []byte(value), nil
}
