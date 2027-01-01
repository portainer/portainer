package testhelpers

import (
	"context"

	portainer "github.com/portainer/portainer/api"
)

type gitService struct {
	clone func(string) error
	id    string
}

// NewGitService creates new mock for portainer.GitService.
func NewGitService(cloneErr error, id string) portainer.GitService {
	return NewGitServiceWithClone(id, func(string) error { return cloneErr })
}

// NewGitServiceWithClone lets tests populate the requested checkout.
func NewGitServiceWithClone(id string, clone func(string) error) portainer.GitService {
	return &gitService{id: id, clone: clone}
}

func (g *gitService) CloneRepository(
	_ context.Context,
	destination,
	repositoryURL,
	referenceName,
	username,
	password string,
	tlsSkipVerify bool,
) error {
	return g.clone(destination)
}

func (g *gitService) LatestCommitID(
	_ context.Context,
	repositoryURL,
	referenceName,
	username,
	password string,
	tlsSkipVerify bool,
) (string, error) {
	return g.id, nil
}

func (g *gitService) ListRefs(
	_ context.Context,
	repositoryURL,
	username,
	password string,
	hardRefresh bool,
	tlsSkipVerify bool,
) ([]string, error) {
	return nil, nil
}

func (g *gitService) ListFiles(
	_ context.Context,
	repositoryURL,
	referenceName,
	username,
	password string,
	dirOnly,
	hardRefresh bool,
	includedExts []string,
	tlsSkipVerify bool,
) ([]string, error) {
	return nil, nil
}
