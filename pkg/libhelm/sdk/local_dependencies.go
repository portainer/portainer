package sdk

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/portainer/portainer/api/filesystem"

	"sigs.k8s.io/yaml"
)

const (
	helmChartFileName         = "Chart.yaml"
	helmRequirementsFileName  = "requirements.yaml" // dependencies of legacy (apiVersion: v1) charts, still loaded by Helm
	helmLocalRepositoryPrefix = "file://"
)

// HelmDependencyFileNames are the chart files that can declare dependencies
var HelmDependencyFileNames = []string{helmChartFileName, helmRequirementsFileName}

// ErrLocalDependencyOutsideRoot is returned when a file:// chart dependency, relative
// or absolute, resolves outside the root directory.
var ErrLocalDependencyOutsideRoot = errors.New("helm chart dependency is outside the repository")

// helmChartDependencies holds the dependency repositories declared in a chart's Chart.yaml or requirements.yaml, e.g.
//
//	dependencies:
//	  - name: common
//	    version: 1.0.0
//	    repository: file://../common                    # local chart, resolved relative to this chart
//	  - name: redis
//	    version: 18.x.x
//	    repository: https://charts.bitnami.com/bitnami  # remote chart, downloaded by the agent
//
// Only the file:// dependencies are local charts. The JSON tags and sigs.k8s.io/yaml match Helm's chart loader, so
// keys are matched case-insensitively and a duplicate key keeps its last value, as in Helm.
type helmChartDependencies struct {
	Dependencies []helmChartDependency `json:"dependencies"`
}

type helmChartDependency struct {
	Repository string `json:"repository"`
}

// ValidateLocalDependencies returns an error wrapping ErrLocalDependencyOutsideRoot
// when a relative or absolute file:// dependency resolves outside rootDir. Helm would
// otherwise load whatever exists at that path.
//
// Missing or invalid chart files are skipped: Helm reports them on load.
func ValidateLocalDependencies(rootDir, chartDir string) error {
	return validateLocalDependencies(rootDir, chartDir, true, map[string]struct{}{})
}

// ValidateRemoteChartLocalDependencies is like ValidateLocalDependencies, but checks
// only relative file:// dependencies and skips absolute ones. An absolute path can
// only be checked on the machine that loads the chart, such as an edge device, so it
// is checked there.
func ValidateRemoteChartLocalDependencies(rootDir, chartDir string) error {
	return validateLocalDependencies(rootDir, chartDir, false, map[string]struct{}{})
}

func validateLocalDependencies(rootDir, chartDir string, absolutePathsAreLocal bool, visited map[string]struct{}) error {
	if _, ok := visited[chartDir]; ok {
		return nil // also stops dependency cycles
	}
	visited[chartDir] = struct{}{}

	for _, dependencyPath := range chartLocalDependencyPaths(chartDir) {
		if !absolutePathsAreLocal && filepath.IsAbs(dependencyPath) {
			continue
		}

		dependencyDir := resolveDependencyDir(chartDir, dependencyPath)
		if !IsInsideDir(rootDir, dependencyDir) {
			return fmt.Errorf("%w: file://%s", ErrLocalDependencyOutsideRoot, dependencyPath)
		}

		if err := validateLocalDependencies(rootDir, dependencyDir, absolutePathsAreLocal, visited); err != nil {
			return err
		}
	}

	return nil
}

// chartLocalDependencyPaths returns the file:// dependency paths declared in the chart
// files of chartDir
func chartLocalDependencyPaths(chartDir string) []string {
	var paths []string
	for _, fileName := range HelmDependencyFileNames {
		content, err := os.ReadFile(filesystem.JoinPaths(chartDir, fileName))
		if err != nil {
			continue
		}

		chartPaths, err := ParseLocalDependencyPaths(content)
		if err != nil {
			continue
		}

		paths = append(paths, chartPaths...)
	}

	return paths
}

// ParseLocalDependencyPaths returns the paths of the file:// dependencies, relative or
// absolute, declared in the content of a Chart.yaml or requirements.yaml.
func ParseLocalDependencyPaths(content []byte) ([]string, error) {
	var chart helmChartDependencies
	if err := yaml.Unmarshal(content, &chart); err != nil {
		return nil, fmt.Errorf("failed to parse chart dependencies: %w", err)
	}

	var paths []string
	for _, dependency := range chart.Dependencies {
		if path, ok := strings.CutPrefix(dependency.Repository, helmLocalRepositoryPrefix); ok {
			paths = append(paths, path)
		}
	}

	return paths, nil
}

// resolveDependencyDir resolves a file:// dependency path the way Helm does: an
// absolute path as is, a relative one against chartDir
func resolveDependencyDir(chartDir, dependencyPath string) string {
	if filepath.IsAbs(dependencyPath) {
		return filepath.Clean(dependencyPath)
	}

	// not filesystem.JoinPaths, which would clamp ".." to chartDir and hide the escape
	// checked by the caller
	return filepath.Clean(chartDir + string(filepath.Separator) + dependencyPath)
}

// IsInsideDir reports whether path is dir or anything under it. It checks for ".." plus a separator, not a bare ".."
// prefix, so a directory named "..charts" is inside.
func IsInsideDir(dir, path string) bool {
	relativePath, err := filepath.Rel(dir, path)
	if err != nil {
		return false
	}

	return relativePath != ".." && !strings.HasPrefix(relativePath, ".."+string(filepath.Separator))
}
