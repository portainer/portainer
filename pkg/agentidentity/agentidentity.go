// Package agentidentity tells a Kubernetes agent who it acts as for a request:
// a user, through their service account token, or the agent's own service
// account, for a signed reason. It is the only code that writes either header.
package agentidentity

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/logs"
	"github.com/portainer/portainer/pkg/agentsign"
)

const tokenHeader = portainer.PortainerAgentKubernetesSATokenHeader

var (
	ErrEmptyToken = errors.New("empty service account token")

	errNoIdentity = errors.New("agent identity is neither a user nor privileged")
)

// Signer signs a request the agent runs as its own service account.
type Signer interface {
	SignRequest(r *http.Request, body []byte, reason agentsign.Reason) error
}

// Identity is who an agent acts as for a Kubernetes request. Build one with
// User or Privileged.
type Identity struct {
	token  string
	reason agentsign.Reason
}

// User is the identity of a user with the service account token token.
func User(token string) (Identity, error) {
	if token == "" {
		return Identity{}, ErrEmptyToken
	}

	return Identity{token: token}, nil
}

// Privileged is the agent's own service account, used for reason.
func Privileged(reason agentsign.Reason) Identity {
	return Identity{reason: reason}
}

// Set removes any token or reason header from r and sets the one id names.
// For a privileged identity it signs r and body. Call it on the request as it
// is finally sent, so the signature matches what the agent receives.
func Set(r *http.Request, body []byte, id Identity, signer Signer) error {
	r.Header.Del(tokenHeader)
	r.Header.Del(agentsign.ReasonHeader)

	switch {
	case id.token != "":
		r.Header.Set(tokenHeader, id.token)

		return nil
	case id.reason != "":
		return signer.SignRequest(r, body, id.reason)
	}

	return errNoIdentity
}

// Transport sends every request through next as one identity.
type Transport struct {
	id     Identity
	signer Signer
	next   http.RoundTripper
}

// NewTransport returns a Transport that sets id on each request it sends
// through next.
func NewTransport(id Identity, signer Signer, next http.RoundTripper) *Transport {
	return &Transport{id: id, signer: signer, next: next}
}

// RoundTrip implements http.RoundTripper.
func (t *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body []byte
	if t.id.reason != "" {
		var err error
		if body, err = bufferBody(r); err != nil {
			return nil, err
		}
	}

	if err := Set(r, body, t.id, t.signer); err != nil {
		return nil, err
	}

	return t.next.RoundTrip(r)
}

// bufferBody returns r's body and leaves r able to send it.
func bufferBody(r *http.Request) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}

	if r.GetBody != nil {
		copied, err := r.GetBody()
		if err != nil {
			return nil, fmt.Errorf("unable to copy the request body: %w", err)
		}
		defer logs.CloseAndLogErr(copied)

		return io.ReadAll(copied)
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		return nil, fmt.Errorf("unable to read the request body: %w", err)
	}

	if err := r.Body.Close(); err != nil {
		return nil, fmt.Errorf("unable to close the request body: %w", err)
	}

	r.Body = io.NopCloser(bytes.NewReader(body))

	return body, nil
}

// StripPrivilegedReason removes a privileged reason header a client sent, so
// only the server can state why an agent should act as itself.
func StripPrivilegedReason(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del(agentsign.ReasonHeader)
		next.ServeHTTP(w, r)
	})
}
