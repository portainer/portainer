package response

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJSONWithStatus(t *testing.T) {
	t.Parallel()
	type TestData struct {
		Message string `json:"message"`
	}

	tests := []struct {
		name   string
		data   any
		status int
	}{
		{
			name:   "Success",
			data:   TestData{Message: "Hello, World!"},
			status: http.StatusOK,
		},
		{
			name:   "Internal Server Error",
			data:   TestData{Message: "Internal Server Error"},
			status: http.StatusInternalServerError,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()

			httpErr := JSONWithStatus(recorder, test.data, test.status)

			assert.Nil(t, httpErr)
			assert.Equal(t, test.status, recorder.Code)
			assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))

			var response TestData
			err := json.Unmarshal(recorder.Body.Bytes(), &response)

			require.NoError(t, err)
			assert.Equal(t, test.data, response)
		})
	}
}

func TestJSON(t *testing.T) {
	t.Parallel()
	type TestData struct {
		Message string `json:"message"`
	}

	tests := []struct {
		name   string
		data   any
		status int
	}{
		{
			name:   "Success",
			data:   TestData{Message: "Hello, World!"},
			status: http.StatusOK,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()

			httpErr := JSONWithStatus(recorder, test.data, test.status)

			assert.Nil(t, httpErr)
			assert.Equal(t, test.status, recorder.Code)
			assert.Equal(t, "application/json", recorder.Header().Get("Content-Type"))

			var response TestData
			err := json.Unmarshal(recorder.Body.Bytes(), &response)
			require.NoError(t, err)
			assert.Equal(t, test.data, response)
		})
	}
}

func TestYAML(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		data     any
		expected string
		invalid  bool
	}{
		{
			name:     "Success",
			data:     "key: value",
			expected: "key: value",
		},
		{
			name:     "Invalid Data",
			data:     123,
			expected: "",
			invalid:  true,
		},
		{
			name: "doesn't support an Object",
			data: map[string]any{
				"key": "value",
			},
			expected: "",
			invalid:  true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()

			httpErr := YAML(recorder, test.data)

			if test.invalid {
				assert.NotNil(t, httpErr)
				assert.Equal(t, http.StatusInternalServerError, httpErr.StatusCode)
				return
			}

			assert.Nil(t, httpErr)
			assert.Equal(t, http.StatusOK, recorder.Code)
			assert.Equal(t, "text/yaml", recorder.Header().Get("Content-Type"))
			assert.Equal(t, test.expected, recorder.Body.String())
		})
	}
}

func TestEmpty(t *testing.T) {
	t.Parallel()
	recorder := httptest.NewRecorder()

	httpErr := Empty(recorder)

	assert.Nil(t, httpErr)
	assert.Equal(t, http.StatusNoContent, recorder.Code)
}

func TestCopyBodyFlushesStream(t *testing.T) {
	t.Parallel()

	pr, pw := io.Pipe()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)

		err := CopyBody(w, &http.Response{ContentLength: -1, Body: pr})
		assert.NoError(t, err)
	}))
	defer srv.Close()
	defer func() {
		require.NoError(t, pw.Close())
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	require.NoError(t, err)

	// The head must arrive before any body is written
	resp, err := srv.Client().Do(req)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, resp.Body.Close())
	}()

	// Each write must reach the client while the stream stays open
	for _, event := range []string{"event1\n", "event2\n"} {
		go func() {
			_, err := pw.Write([]byte(event))
			assert.NoError(t, err)
		}()

		buf := make([]byte, len(event))
		_, err = io.ReadFull(resp.Body, buf)
		require.NoError(t, err)
		require.Equal(t, event, string(buf))
	}
}

func TestCopyBodyWithoutFlushSupport(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	w := struct{ http.ResponseWriter }{rec}

	err := CopyBody(w, &http.Response{ContentLength: -1, Body: io.NopCloser(strings.NewReader("event1\nevent2\n"))})
	require.NoError(t, err)
	require.Equal(t, "event1\nevent2\n", rec.Body.String())
}
