package compose

import (
	"bytes"
	"strings"
	"testing"

	"github.com/docker/docker/pkg/stdcopy"
	"github.com/stretchr/testify/require"
)

func TestCopyLogs(t *testing.T) {
	t.Parallel()

	var multiplexed bytes.Buffer
	_, err := stdcopy.NewStdWriter(&multiplexed, stdcopy.Stdout).Write([]byte("pulling image\n"))
	require.NoError(t, err)
	_, err = stdcopy.NewStdWriter(&multiplexed, stdcopy.Stderr).Write([]byte("error: not found\n"))
	require.NoError(t, err)

	tests := []struct {
		name     string
		src      string
		tty      bool
		expected string
	}{
		{name: "splits multiplexed logs into plain text", src: multiplexed.String(), expected: "pulling image\nerror: not found\n"},
		{name: "keeps TTY logs as they are", src: "plain output\n", tty: true, expected: "plain output\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var out bytes.Buffer
			require.NoError(t, copyLogs(&out, strings.NewReader(tt.src), tt.tty))
			require.Equal(t, tt.expected, out.String())
		})
	}
}
