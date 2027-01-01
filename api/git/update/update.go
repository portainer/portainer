package update

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pkg/errors"

	portainer "github.com/portainer/portainer/api"
	"github.com/portainer/portainer/api/filesystem"
	"github.com/portainer/portainer/api/git"
	gittypes "github.com/portainer/portainer/api/git/types"
	"github.com/rs/zerolog/log"
)

// UpdateGitObject updates a git object based on its config
func UpdateGitObject(ctx context.Context, gitService portainer.GitService, objId string, gitConfig *gittypes.RepoConfig, enableVersionFolder bool, projectPath string) (bool, string, error) {
	if gitConfig == nil {
		return false, "", nil
	}

	log.Debug().
		Str("url", gitConfig.URL).
		Str("ref", gitConfig.ReferenceName).
		Str("object", objId).
		Msg("the object has a git config, try to poll from git repository")

	username, password := git.GetCredentials(gitConfig.Authentication)

	fetchCtx, cancel := context.WithTimeout(ctx, time.Minute)
	newHash, err := gitService.LatestCommitID(
		fetchCtx,
		gitConfig.URL,
		gitConfig.ReferenceName,
		username,
		password,
		gitConfig.TLSSkipVerify,
	)
	cancel()
	if err != nil {
		if fetchCtx.Err() == context.DeadlineExceeded {
			log.Error().Str("object", objId).Msg("git fetch timed out after 1 minute")
		}

		return false, "", errors.WithMessagef(err, "failed to fetch latest commit id of %v", objId)
	}

	hashChanged := !strings.EqualFold(newHash, gitConfig.ConfigHash)

	if !hashChanged {
		log.Debug().
			Str("hash", newHash).
			Str("url", gitConfig.URL).
			Str("ref", gitConfig.ReferenceName).
			Str("object", objId).
			Msg("git repo is up to date")

		return false, newHash, nil
	}

	clone := func(dst string) error {
		return gitService.CloneRepository(ctx, dst, gitConfig.URL, gitConfig.ReferenceName, username, password, gitConfig.TLSSkipVerify)
	}

	if enableVersionFolder {
		dir := filesystem.JoinPaths(projectPath, newHash)
		err = clone(dir)
		if err != nil {
			removeClone(dir)
		}
	} else {
		err = cloneAndReplace(projectPath, clone)
	}
	if err != nil {
		return false, "", errors.WithMessagef(err, "failed to do a fresh clone of %v", objId)
	}

	log.Debug().
		Str("hash", newHash).
		Str("url", gitConfig.URL).
		Str("ref", gitConfig.ReferenceName).
		Str("object", objId).
		Msg("git repo cloned updated")

	return true, newHash, nil
}

// Clone beside the live checkout so a failed clone leaves it intact and a
// successful update drops files that no longer exist in Git.
func cloneAndReplace(target string, clone func(string) error) error {
	target = filepath.Clean(target)
	parent := filepath.Dir(target)
	if target == parent || filepath.Base(target) == ".." {
		return errors.New("invalid git project path")
	}

	staged, err := cloneToTmp(parent, clone)
	if err != nil {
		return err
	}
	defer removeClone(staged)

	info, err := os.Lstat(target)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	mode := os.FileMode(0o755)
	if info != nil {
		if !info.IsDir() {
			return errors.Errorf("git project path %q is not a directory", target)
		}
		mode = info.Mode().Perm()
	}
	if err := os.Chmod(staged, mode); err != nil {
		return err
	}
	if info == nil {
		return os.Rename(staged, target)
	}

	backup := target + "-" + filepath.Base(staged)
	if err := os.Rename(target, backup); err != nil {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		if restoreErr := os.Rename(backup, target); restoreErr != nil {
			return errors.Wrapf(err, "failed to restore %q from %q: %v", target, backup, restoreErr)
		}
		return err
	}
	removeClone(backup)
	return nil
}

func removeClone(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		log.Warn().Err(err).Str("dir", dir).Msg("failed to remove git checkout")
	}
}
