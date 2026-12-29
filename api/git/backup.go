package git

import (
	"context"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/filesystem"
	gittypes "github.com/portainer/portainer/api/git/types"

	"github.com/pkg/errors"
	"github.com/rs/zerolog/log"
)

var (
	ErrInvalidGitCredential = errors.New("Invalid git credential")
)

type CloneOptions struct {
	ProjectPath   string
	URL           string
	ReferenceName string
	Username      string
	Password      string
	// TLSSkipVerify skips SSL verification when cloning the Git repository
	TLSSkipVerify bool `example:"false"`
}

func (options CloneOptions) backupPath() string { return options.ProjectPath + "-old" }

// RestoreBackup replaces a new checkout when saving its metadata failed.
func (options CloneOptions) RestoreBackup() error {
	return filesystem.MoveDirectory(options.backupPath(), options.ProjectPath, true)
}

func CloneWithBackup(ctx context.Context, gitService portainer.GitService, fileService portainer.FileService, options CloneOptions) (clean func(), err error) {
	backupProjectPath := options.backupPath()
	cleanUp := false
	cleanFn := func() {
		if !cleanUp {
			return
		}

		if err := fileService.RemoveDirectory(backupProjectPath); err != nil {
			log.Warn().Err(err).Msg("unable to remove git repository directory")
		}
	}

	if err := filesystem.MoveDirectory(options.ProjectPath, backupProjectPath, true); err != nil {
		return cleanFn, errors.WithMessage(err, "Unable to move git repository directory")
	}

	cleanUp = true

	if err := gitService.CloneRepository(
		ctx,
		options.ProjectPath,
		options.URL,
		options.ReferenceName,
		options.Username,
		options.Password,
		options.TLSSkipVerify,
	); err != nil {
		cleanUp = false
		if err := options.RestoreBackup(); err != nil {
			log.Warn().Err(err).Msg("failed restoring backup folder")
		}

		if errors.Is(err, gittypes.ErrAuthenticationFailure) {
			return cleanFn, errors.WithMessage(err, ErrInvalidGitCredential.Error())
		}

		return cleanFn, errors.WithMessage(err, "Unable to clone git repository")
	}

	return cleanFn, nil
}
