package git

import (
	"context"
	"errors"

	gittypes "github.com/portainer/portainer/api/git/types"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// clientSafeErrors carry messages written by Portainer or go-git itself, with
// nothing taken from the remote end or the server's network.
var clientSafeErrors = []error{
	gittypes.ErrIncorrectRepositoryURL,
	gittypes.ErrAuthenticationFailure,
	gittypes.ErrAuthorizationFailure,
	gittypes.ErrTLSVerificationFailure,
	gittypes.ErrSymlinkDetected,
	plumbing.ErrReferenceNotFound,
	transport.ErrEmptyRemoteRepository,
	context.Canceled,
	context.DeadlineExceeded,
}

// ClientError returns a version of a git failure that is safe to return to an
// API caller. Transport errors can carry the remote's response body and the
// server's dial errors, so anything unrecognised becomes ErrRepositoryUnreachable.
func ClientError(err error) error {
	for _, safe := range clientSafeErrors {
		if errors.Is(err, safe) {
			return safe
		}
	}

	return gittypes.ErrRepositoryUnreachable
}
