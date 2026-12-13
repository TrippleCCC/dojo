package pool

import (
	"dojo/util"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Represents a dojo workspace pool
type WorkspacePool struct {
	dojoDir    string   // dojo base directory that manages this pool
	path       string   // path inside dojo directory to this pool
	workspaces []string //  workspace ids within "${dojoDir}/${path}"
}

var (
	NotAJJRepo     = errors.New("given path is not a valid jj repo")
	NotInitialized = errors.New("dojo pool has not be initalized for given jj repo")
)

// Pattern for dojo workspace dirs
var dojoPoolSubdirRegex = regexp.MustCompile(`^dojo-\d+$`)

// Attempts to resolve a workspace pool from the current working direcotry
func ResolveDojoWorkspacePoolFromCWD(dojoDirPath string) (*WorkspacePool, error) {
	absJJRepoPath, err := getRepositoryRoot()
	if err != nil {
		return nil, err
	}

	return resolveDojoWorkspacePool(absJJRepoPath, dojoDirPath)
}

// Given a path to a repo and a dojo dir path, attempt to resolve the associated
// workspace pool.
//
// Its assumed that repoAbsPath is a valid jj repo.
//
// Note that repoAbsPath can be a path to any jj repo on the system, INCLUDING ones
// managed by dojo.
func resolveDojoWorkspacePool(repoAbsPath, dojoDirPath string) (*WorkspacePool, error) {
	// Check if repoAbsPath is managed by dojo
	isManagedByDojo, err := util.IsSubpath(dojoDirPath, repoAbsPath)
	if err != nil {
		return nil, err
	}

	if isManagedByDojo {
		dojoRelativePath, err := filepath.Rel(dojoDirPath, repoAbsPath)
		if err != nil {
			return nil, err
		}

		workspacePool := WorkspacePool{
			dojoDir: dojoDirPath,
			path:    filepath.Dir(dojoRelativePath), // path to dojo pool repo
		}

		workspaces, err := getWorkspaceNames(filepath.Dir(repoAbsPath))
		if err != nil {
			return nil, err
		}

		workspacePool.workspaces = workspaces
		return &workspacePool, nil
	}

	// See if the dojo has been initialized for repo
	homeRelativeRepoPath, err := util.GetPathRelativeToUserHome(repoAbsPath)
	if err != nil {
		return nil, err
	}

	expectedDojoPoolDir := filepath.Join(dojoDirPath, filepath.Dir(homeRelativeRepoPath))
	dojoPoolDirExists, err := util.DirExists(expectedDojoPoolDir)
	if err != nil {
		return nil, err
	}

	if !dojoPoolDirExists {
		return nil, NotInitialized
	}

	// Also check that there is default repo symlinked to repoAbsPath
	err = os.Symlink(repoAbsPath, filepath.Join(expectedDojoPoolDir, "default"))
	if err != nil {
		return nil, NotInitialized
	}

	workspacePool := WorkspacePool{
		dojoDir: dojoDirPath,
		path:    filepath.Dir(homeRelativeRepoPath),
	}

	workspaces, err := getWorkspaceNames(expectedDojoPoolDir)
	if err != nil {
		return nil, err
	}

	workspacePool.workspaces = workspaces
	return &workspacePool, nil
}

// Detects the underlying Jujutsu repository environment.
//
// Returns jj workspace/repo root path (absolute path) if the
// cwd is a jj repo.
func getRepositoryRoot() (string, error) {
	workspaceCmd := exec.Command("jj", "workspace", "root", "--no-pager")
	repoRootDirBytes, err := workspaceCmd.CombinedOutput()
	if err != nil {
		// This means that the cwd is not a workspace
		return "", NotAJJRepo
	}

	return strings.TrimSpace(string(repoRootDirBytes)), nil
}

func getWorkspaceNames(dojoRepoPath string) ([]string, error) {
	subdirectories, err := util.GetDirectSubdirectories(dojoRepoPath)
	if err != nil {
		return nil, err
	}

	dojoPoolSubdirectories := util.Filter(slices.Values(subdirectories), func(subdir string) bool {
		return dojoPoolSubdirRegex.MatchString(subdir) || subdir == "default"
	})
	return slices.Collect(dojoPoolSubdirectories), nil
}
