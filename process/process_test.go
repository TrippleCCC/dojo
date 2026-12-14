package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestParseLsofCWDOutput(t *testing.T) {
	tests := []struct {
		name   string
		output string
		want   []info
	}{
		{
			name:   "empty output",
			output: "",
			want:   nil,
		},
		{
			name: "multiple processes",
			output: "p100\nczsh\nfcwd\nn/Users/test/repo\n" +
				"p200\ncgopls\nfcwd\nn/Users/test/other dir\n",
			want: []info{
				{pid: 100, name: "zsh", cwd: "/Users/test/repo"},
				{pid: 200, name: "gopls", cwd: "/Users/test/other dir"},
			},
		},
		{
			name:   "process without cwd line is skipped",
			output: "p100\nczsh\nfcwd\np200\ncsleep\nfcwd\nn/tmp\n",
			want: []info{
				{pid: 200, name: "sleep", cwd: "/tmp"},
			},
		},
		{
			name: "lsof permission error line is skipped",
			output: "p100\ncQuickLookUIService\nfcwd\nncwd|rtd info error: Operation not permitted\n" +
				"p200\nczsh\nfcwd\nn/tmp\n",
			want: []info{
				{pid: 200, name: "zsh", cwd: "/tmp"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := parseLsofCWDOutput(tc.output)
			if !slices.Equal(got, tc.want) {
				t.Errorf("parseLsofCWDOutput(%q) = %+v, want %+v", tc.output, got, tc.want)
			}
		})
	}
}

func TestFindProcessInWorkspace(t *testing.T) {
	rootDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("filepath.EvalSymlinks failed: %v", err)
	}

	repoDir := filepath.Join(rootDir, "repo")
	subDir := filepath.Join(repoDir, "pkg", "sub")
	otherDir := filepath.Join(rootDir, "other")
	for _, dir := range []string{subDir, otherDir} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("os.MkdirAll(%q) failed: %v", dir, err)
		}
	}

	defaultLink := filepath.Join(rootDir, "default")
	if err := os.Symlink(repoDir, defaultLink); err != nil {
		t.Fatalf("os.Symlink(%q, %q) failed: %v", repoDir, defaultLink, err)
	}

	tests := []struct {
		name          string
		workspacePath string
		processes     []info
		skipPIDs      []int
		want          *Details
	}{
		{
			name:          "process in workspace root",
			workspacePath: repoDir,
			processes: []info{
				{pid: 10, name: "zsh", cwd: otherDir},
				{pid: 20, name: "hx", cwd: repoDir},
			},
			want: &Details{InUse: true, PID: 20, Name: "hx"},
		},
		{
			name:          "process in workspace subdirectory",
			workspacePath: repoDir,
			processes: []info{
				{pid: 30, name: "zsh", cwd: subDir},
			},
			want: &Details{InUse: true, PID: 30, Name: "zsh"},
		},
		{
			name:          "default symlink resolves to target repo",
			workspacePath: defaultLink,
			processes: []info{
				{pid: 40, name: "gopls", cwd: subDir},
			},
			want: &Details{InUse: true, PID: 40, Name: "gopls"},
		},
		{
			name:          "skips current and parent pids",
			workspacePath: repoDir,
			processes: []info{
				{pid: 100, cwd: repoDir},
				{pid: 101, cwd: subDir},
			},
			skipPIDs: []int{100, 101},
			want:     nil,
		},
		{
			name:          "idle workspace",
			workspacePath: repoDir,
			processes: []info{
				{pid: 50, cwd: otherDir},
			},
			want: nil,
		},
		{
			name:          "non-absolute cwd is ignored",
			workspacePath: repoDir,
			processes: []info{
				{pid: 60, cwd: "cwd|rtd info error: Operation not permitted"},
			},
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := findProcessInWorkspace(tc.workspacePath, tc.processes, tc.skipPIDs...)
			if tc.want == nil {
				if got != nil {
					t.Errorf("findProcessInWorkspace(%q) = %+v, want nil", tc.workspacePath, got)
				}
				return
			}
			if got == nil {
				t.Fatalf("findProcessInWorkspace(%q) = nil, want %+v", tc.workspacePath, tc.want)
			}
			if *got != *tc.want {
				t.Errorf("findProcessInWorkspace(%q) = %+v, want %+v", tc.workspacePath, *got, *tc.want)
			}
		})
	}
}

func TestCheckWorkspaceInUse(t *testing.T) {
	rootDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("filepath.EvalSymlinks failed: %v", err)
	}

	wsDir := filepath.Join(rootDir, "dojo-1")
	if err := os.MkdirAll(wsDir, 0755); err != nil {
		t.Fatalf("os.MkdirAll(%q) failed: %v", wsDir, err)
	}

	defaultLink := filepath.Join(rootDir, "default")
	if err := os.Symlink(wsDir, defaultLink); err != nil {
		t.Fatalf("os.Symlink(%q, %q) failed: %v", wsDir, defaultLink, err)
	}

	if got := CheckWorkspaceInUse(wsDir); got != nil {
		t.Fatalf("CheckWorkspaceInUse(%q) = %+v, want nil", wsDir, got)
	}

	cmd := exec.Command("sleep", "30")
	cmd.Dir = wsDir
	if err := cmd.Start(); err != nil {
		t.Fatalf("failed to start sleep process: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	childPID := cmd.Process.Pid

	for _, targetPath := range []string{wsDir, defaultLink} {
		got := CheckWorkspaceInUse(targetPath)
		if got == nil {
			t.Errorf("CheckWorkspaceInUse(%q) = nil, want PID %d", targetPath, childPID)
			continue
		}
		if !got.InUse || got.PID != childPID || got.Name != "sleep" {
			t.Errorf("CheckWorkspaceInUse(%q) = %+v, want {InUse:true PID:%d Name:sleep}", targetPath, *got, childPID)
		}
	}

	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("failed to kill sleep process: %v", err)
	}
	_ = cmd.Wait()

	if got := CheckWorkspaceInUse(wsDir); got != nil {
		t.Errorf("CheckWorkspaceInUse(%q) after process exit = %+v, want nil", wsDir, got)
	}
}
