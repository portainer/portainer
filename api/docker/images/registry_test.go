package images

import (
	"testing"

	portainer "github.com/portainer/portainer/api"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFindBestMatchNeedAuthRegistry(t *testing.T) {
	t.Parallel()
	is := assert.New(t)

	t.Run("", func(t *testing.T) {
		image := "USERNAME/nginx:latest"
		registries := []portainer.Registry{createNewRegistry("docker.io", "USERNAME", false),
			createNewRegistry("hub-mirror.c.163.com", "", false)}
		r, err := findBestMatchRegistry(image, registries)
		require.NoError(t, err)
		is.NotNil(r)
		is.False(r.Authentication)
		is.Equal("docker.io", r.URL)
	})

	t.Run("", func(t *testing.T) {
		image := "USERNAME/nginx:latest"
		registries := []portainer.Registry{createNewRegistry("docker.io", "", false),
			createNewRegistry("hub-mirror.c.163.com", "USERNAME", false)}
		r, err := findBestMatchRegistry(image, registries)
		require.NoError(t, err)
		is.NotNil(r)
		is.False(r.Authentication)
		is.Equal("docker.io", r.URL)
	})

	t.Run("", func(t *testing.T) {
		image := "docker.io/<USERNAME>/nginx:latest"
		registries := []portainer.Registry{createNewRegistry("docker.io", "USERNAME", true),
			createNewRegistry("hub-mirror.c.163.com", "", false)}
		r, err := findBestMatchRegistry(image, registries)
		require.NoError(t, err)
		is.NotNil(r)
		is.True(r.Authentication)
		is.Equal("docker.io", r.URL)
	})

	t.Run("", func(t *testing.T) {
		image := "portainer/portainer-ee:latest"
		registries := []portainer.Registry{createNewRegistry("docker.io", "", true)}
		r, err := findBestMatchRegistry(image, registries)
		require.NoError(t, err)
		is.NotNil(r)
		is.True(r.Authentication)
		is.Equal("docker.io", r.URL)
	})
}

func TestFindBestMatchRegistryCachesResult(t *testing.T) {
	t.Parallel()

	repository := "caching-test/nginx:latest"
	registries := []portainer.Registry{createNewRegistry("docker.io", "", true)}

	r, err := findBestMatchRegistry(repository, registries)
	require.NoError(t, err)

	cached, err := cachedRegistry(repository)
	require.NoError(t, err)
	require.Equal(t, r.URL, cached.URL)
	require.Equal(t, r.Authentication, cached.Authentication)
}

func TestFindBestMatchRegistryGithubOrganisation(t *testing.T) {
	t.Parallel()

	// results are cached per image name, so every case uses its own image name
	tests := []struct {
		name                 string
		image                string
		registries           []portainer.Registry
		expectedOrganisation string
	}{
		{
			name:                 "organisation registry listed first wins over personal registry",
			image:                "ghcr.io/org-a/issue-org-first:latest",
			registries:           []portainer.Registry{createNewGithubRegistry("org-a"), createNewGithubRegistry("")},
			expectedOrganisation: "org-a",
		},
		{
			name:                 "organisation registry listed last wins over personal registry",
			image:                "ghcr.io/org-a/issue-org-last:latest",
			registries:           []portainer.Registry{createNewGithubRegistry(""), createNewGithubRegistry("org-a")},
			expectedOrganisation: "org-a",
		},
		{
			name:                 "organisation is compared case-insensitively",
			image:                "ghcr.io/org-a/case-insensitive-org:latest",
			registries:           []portainer.Registry{createNewGithubRegistry(""), createNewGithubRegistry("Org-A")},
			expectedOrganisation: "Org-A",
		},
		{
			name:                 "organisation only matches a whole path segment",
			image:                "ghcr.io/org-a/segment-check:latest",
			registries:           []portainer.Registry{createNewGithubRegistry("org"), createNewGithubRegistry("")},
			expectedOrganisation: "",
		},
		{
			name:                 "organisation registry is not chosen by URL when no organisation matches",
			image:                "ghcr.io/someone-else/unmatched-org:latest",
			registries:           []portainer.Registry{createNewGithubRegistry("org-a"), createNewGithubRegistry("")},
			expectedOrganisation: "",
		},
		{
			name:                 "last URL matched registry is kept when all use other organisations",
			image:                "ghcr.io/someone-else/only-other-orgs:latest",
			registries:           []portainer.Registry{createNewGithubRegistry("org-a"), createNewGithubRegistry("org-b")},
			expectedOrganisation: "org-b",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := findBestMatchRegistry(tt.image, tt.registries)
			require.NoError(t, err)
			require.NotNil(t, r)
			require.Equal(t, tt.expectedOrganisation, r.Github.OrganisationName)
		})
	}
}

func createNewGithubRegistry(organisation string) portainer.Registry {
	registry := portainer.Registry{
		URL:  "ghcr.io",
		Type: portainer.GithubRegistry,
	}

	if organisation != "" {
		registry.Github.UseOrganisation = true
		registry.Github.OrganisationName = organisation
	}

	return registry
}

func createNewRegistry(domain, username string, auth bool) portainer.Registry {
	registry := portainer.Registry{
		URL:            domain,
		Authentication: auth,
		Username:       username,
	}

	if domain == "docker.io" {
		registry.Type = portainer.DockerHubRegistry
	}

	return registry
}
