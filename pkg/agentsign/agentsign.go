// Package agentsign signs a request the server sends to an agent, and checks
// that signature on the agent, so the agent can tell a request a server route
// made on purpose from one a generic proxy forwarded. Every signature names the
// reason the agent may act as its own service account for that request.
package agentsign

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

const (
	SignatureHeader = "X-PortainerAgent-Request-Signature"
	TimestampHeader = "X-PortainerAgent-Request-Timestamp"
	ReasonHeader    = "X-PortainerAgent-Privileged-Reason"
)

// Reason names why the server asks the agent to act as its own service account
// instead of as a user.
type Reason string

const (
	// ReasonPortainer is Portainer's own work: snapshots, setting up user
	// service accounts, and reads the server filters for a non-admin.
	ReasonPortainer Reason = "portainer"
	// ReasonAdmin is a request made for a Portainer administrator.
	ReasonAdmin Reason = "admin"
	// ReasonKubectlShell is an exec into a user's kubectl shell pod.
	ReasonKubectlShell Reason = "kubectl-shell"
	// ReasonNodeShell is an exec into an administrator's node shell pod.
	ReasonNodeShell Reason = "node-shell"
)

var (
	ErrInvalid       = errors.New("invalid request signature")
	ErrUnknownReason = errors.New("unknown privileged reason")
)

// ParseReason returns s as a Reason, or ErrUnknownReason when s names none.
func ParseReason(s string) (Reason, error) {
	switch reason := Reason(s); reason {
	case ReasonPortainer, ReasonAdmin, ReasonKubectlShell, ReasonNodeShell:
		return reason, nil
	}

	return "", fmt.Errorf("%w: %q", ErrUnknownReason, s)
}

// Sign sets the reason and signature headers on r for body, signed with key
// at now. Call it on the request as it is finally sent, in a RoundTripper:
// httputil.ReverseProxy re-encodes the query after its Director or Rewrite
// runs, so a signature made there may not match what the agent receives.
func Sign(r *http.Request, body []byte, reason Reason, key *ecdsa.PrivateKey, now time.Time) error {
	if _, err := ParseReason(string(reason)); err != nil {
		return err
	}

	timestamp := strconv.FormatInt(now.Unix(), 10)

	signature, err := ecdsa.SignASN1(rand.Reader, key, digest(r, body, reason, timestamp))
	if err != nil {
		return fmt.Errorf("unable to sign the request: %w", err)
	}

	r.Header.Set(ReasonHeader, string(reason))
	r.Header.Set(SignatureHeader, base64.StdEncoding.EncodeToString(signature))
	r.Header.Set(TimestampHeader, timestamp)

	return nil
}

// Verify checks that r carries a signature of its method, path, query, body,
// reason and timestamp, made with the private half of key, and returns the
// signed reason. The timestamp is signed but not compared with any clock: the
// agent's node may keep the wrong time, and a refused request breaks the
// environment.
func Verify(r *http.Request, body []byte, key *ecdsa.PublicKey) (Reason, error) {
	reason, err := ParseReason(r.Header.Get(ReasonHeader))
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalid, err)
	}

	timestamp := r.Header.Get(TimestampHeader)
	if _, err := strconv.ParseInt(timestamp, 10, 64); err != nil {
		return "", fmt.Errorf("%w: missing or malformed timestamp", ErrInvalid)
	}

	signature, err := base64.StdEncoding.DecodeString(r.Header.Get(SignatureHeader))
	if err != nil || len(signature) == 0 {
		return "", fmt.Errorf("%w: missing or malformed signature", ErrInvalid)
	}

	if !ecdsa.VerifyASN1(key, digest(r, body, reason, timestamp), signature) {
		return "", fmt.Errorf("%w: it does not match the request", ErrInvalid)
	}

	return reason, nil
}

func digest(r *http.Request, body []byte, reason Reason, timestamp string) []byte {
	bodySum := sha256.Sum256(body)
	message := r.Method + "\n" + r.URL.Path + "\n" + r.URL.RawQuery + "\n" + hex.EncodeToString(bodySum[:]) + "\n" + string(reason) + "\n" + timestamp
	sum := sha256.Sum256([]byte(message))

	return sum[:]
}
