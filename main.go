// dojo is a command-line interface tool to create and manage a dynamic pool of
// Juutsu (jj) workspaces for a given repository
package main

import (
	"context"
	"dojo/pool"
	"dojo/process"
	"dojo/util"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
)

// This is the directory that all dojo managed workspaces are in
const DEFAULT_DOJO_MANAGEMENT_DIR_NAME = ".dojo/"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintf(os.Stderr, "expected 'list' subcommand")
		os.Exit(1)
	}

	// Environment configed dojo directory
	dojoDirectory := os.Getenv("DOJO_DIR")
	if dojoDirectory == "" {
		userHomePath, err := os.UserHomeDir()
		if err != nil {
			fmt.Fprintf(os.Stderr, "error getting the users home repository: %v\n", err)
			os.Exit(1)
		}
		dojoDirectory = filepath.Join(userHomePath, DEFAULT_DOJO_MANAGEMENT_DIR_NAME)
	}

	// Create the dojo direcotry if it doesnt exist
	err := maybeCreateDojoDirectory(dojoDirectory)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error while configuring dojo pool: %v\n", err)
		os.Exit(1)
	}

	subcommand := os.Args[1]

	if subcommand == "init" {
		initDojoPool(dojoDirectory)
	}

	workspacePool, err := pool.ResolveDojoWorkspacePoolFromCWD(dojoDirectory)
	switch err {
	case pool.NotAJJRepo:
		fmt.Fprintln(os.Stderr, "Please run dojo in a valid jj repository")
		os.Exit(1)
	case pool.NotInitialized:
		fmt.Fprintln(os.Stderr, "dojo has not been intialized for this repository, please run 'dojo init'.")
		os.Exit(1)
	default:
		if err != nil {
			fmt.Fprintln(os.Stderr, "error resolving dojo workspace pool: ", err)
			os.Exit(1)
		}
	}

	switch os.Args[1] {
	case "list":
		listAllPoolWorkspaces(workspacePool)
	case "create":
		createNewWorkspace(workspacePool)
	case "delete":
		if len(os.Args) < 3 {
			fmt.Fprintln(os.Stderr, "expected workspace name: dojo delete <workspace-name>")
			os.Exit(1)
		}
		deleteWorkspace(workspacePool, os.Args[2])
	default:
		fmt.Fprintf(os.Stderr, "expected 'init', 'list', 'create', or 'delete' subcommand\n")
		os.Exit(1)
	}
}

func deleteWorkspace(workspacePool *pool.WorkspacePool, workspaceName string) {
	err := workspacePool.DeleteWorkspace(context.Background(), workspaceName)
	switch {
	case errors.Is(err, pool.ErrCannotDeleteDefaultWorkspace):
		fmt.Fprintln(os.Stderr, "cannot delete the default workspace")
		os.Exit(1)
	case errors.Is(err, pool.ErrWorkspaceNotFound):
		fmt.Fprintf(os.Stderr, "workspace %q not found in pool\n", workspaceName)
		os.Exit(1)
	case errors.Is(err, pool.ErrWorkspaceInUse):
		fmt.Fprintf(os.Stderr, "cannot delete workspace %q: %v\n", workspaceName, err)
		os.Exit(1)
	case err != nil:
		fmt.Fprintf(os.Stderr, "failed to delete workspace %q: %v\n", workspaceName, err)
		os.Exit(1)
	}

	fmt.Printf("Successfully deleted workspace '%s'\n", workspaceName)
	os.Exit(0)
}

func createNewWorkspace(workspacePool *pool.WorkspacePool) {
	ws, err := workspacePool.CreateNewWorkspace(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create new workspace: %v", err)
		os.Exit(1)
	}

	fmt.Printf("Successfully created new workspace '%s' at '%s'\n", ws.Name, ws.AbsPath)
	os.Exit(0)
}

func maybeCreateDojoDirectory(dojoDirectory string) error {
	exists, err := util.DirExists(dojoDirectory)
	if err != nil {
		return fmt.Errorf("error checking dojo directory existance: %w", err)
	}
	if exists {
		return nil
	}

	err = os.MkdirAll(dojoDirectory, 0755)
	if err != nil {
		return fmt.Errorf("error creating dojo directory '%s': %w", dojoDirectory, err)
	}

	return nil
}

// Initializes a dojo pool under dojoDirPath.
func initDojoPool(dojoDirPath string) {
	workspacePool, err := pool.CreateWorkspacePoolFromCWD(dojoDirPath)

	switch err {
	case pool.DojoWorkspacePoolAlreadyExists:
		fmt.Println("dojo workspace pool already initalized for", workspacePool.RepoPath())
		os.Exit(0)
	case pool.InitilaisedInDojoManagedWorkspace:
		fmt.Fprintf(os.Stderr, "Cannot run initilaization inside dojo managed workspace\n")
		os.Exit(1)
	default:
		if err != nil {
			fmt.Fprintln(os.Stderr, "error occured while creating dojo workspace pool: ", err)
			os.Exit(1)
		}
	}

	fmt.Println("Successfully created dojo workspace pool!")
	os.Exit(0)
}

// Lists all dojo pool workspaces and displays their current status
//
// All dojo workspaces are found underneath dojoDirPath. repoRootDirPath and dojoDirPath
// is assumed to be a absolute path.
func listAllPoolWorkspaces(workspacePool *pool.WorkspacePool) {
	var output strings.Builder
	tableTitle := fmt.Sprintf("Dojo Workspace Pool for Project: %s", workspacePool.RepoPath())
	subtitle := fmt.Sprintf("   managed under '%s'", workspacePool.DojoDirPath())
	separator := strings.Repeat("-", len(tableTitle))
	output.WriteString(tableTitle)
	output.WriteString("\n")
	output.WriteString(subtitle)
	output.WriteString("\n")
	output.WriteString(separator)
	output.WriteString("\n")

	workspaces, err := workspacePool.Workspaces()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error listing workspaces: %v\n", err)
		os.Exit(1)
	}

	// Create columns for workspace details
	w := tabwriter.NewWriter(&output, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "WORKSPCE NAME\tSTATUS\tDETAILS")

	for _, workspace := range workspaces {
		// TODO: This operation is semi expensive, might be a good idea to run in parallel
		// for all workspaces
		processDetails := process.CheckWorkspaceInUse(workspace.AbsPath)

		var (
			status  string
			details string
		)
		if processDetails != nil {
			status = "[IN USE]"
			if processDetails.Name != "" {
				details = fmt.Sprintf("by %d (%s)", processDetails.PID, processDetails.Name)
			} else {
				details = fmt.Sprintf("by %d", processDetails.PID)
			}
		} else {
			status = "[IDLE]"
			details = "--"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", workspace.Name, status, details)
	}
	w.Flush()

	fmt.Print(output.String() + "\n")
	os.Exit(0)
}
