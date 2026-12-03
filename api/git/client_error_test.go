package git

import (
	"context"
	"errors"
	"fmt"
	"testing"

	gittypes "github.com/portainer/portainer/api/git/types"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/stretchr/testify/assert"
)

func TestClientError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		err      error
		expected error
	}{
		{
			name:     "known error passes through",
			err:      gittypes.ErrAuthorizationFailure,
			expected: gittypes.ErrAuthorizationFailure,
		},
		{
			name:     "wrapped known error is unwrapped",
			err:      fmt.Errorf("failed to list repository refs: %w", gittypes.ErrIncorrectRepositoryURL),
			expected: gittypes.ErrIncorrectRepositoryURL,
		},
		{
			name:     "missing reference passes through",
			err:      fmt.Errorf("failed to clone git repository: %w", plumbing.ErrReferenceNotFound),
			expected: plumbing.ErrReferenceNotFound,
		},
		{
			name:     "context cancellation passes through",
			err:      fmt.Errorf("Get \"http://example.com/x\": %w", context.Canceled),
			expected: context.Canceled,
		},
		{
			name:     "dial error is replaced",
			err:      errors.New(`Get "http://127.0.0.1:1/x/info/refs?service=git-upload-pack": dial tcp 127.0.0.1:1: connect: connection refused`),
			expected: gittypes.ErrRepositoryUnreachable,
		},
		{
			name:     "unexpected status is replaced",
			err:      errors.New(`unexpected client error: unexpected requesting "http://10.0.0.1/x/info/refs?service=git-upload-pack" status code: 400`),
			expected: gittypes.ErrRepositoryUnreachable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.expected, ClientError(tt.err))
		})
	}
}
