package cmd

import (
	"os"
	"testing"

	"kentra.io/claudebox/internal/docker"
)

func TestBranchInMergedOutput(t *testing.T) {
	tests := []struct {
		name   string
		output string
		branch string
		want   bool
	}{
		{
			name:   "plain branch listed",
			output: "  main\n  feature\n",
			branch: "feature",
			want:   true,
		},
		{
			name:   "current branch with star prefix",
			output: "* main\n  feature\n",
			branch: "main",
			want:   true,
		},
		{
			name:   "worktree branch with plus prefix",
			output: "* main\n+ feature\n",
			branch: "feature",
			want:   true,
		},
		{
			name:   "branch not in list",
			output: "* main\n  other\n",
			branch: "feature",
			want:   false,
		},
		{
			name:   "empty output",
			output: "",
			branch: "feature",
			want:   false,
		},
		{
			name:   "no partial match",
			output: "  feature-v2\n",
			branch: "feature",
			want:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := branchInMergedOutput(tt.output, tt.branch)
			if got != tt.want {
				t.Errorf("branchInMergedOutput(%q, %q) = %v, want %v", tt.output, tt.branch, got, tt.want)
			}
		})
	}
}

func TestWorktreeCommandEmpty(t *testing.T) {
	mock := &docker.MockCommander{}
	exitCode := WorktreeCommand(mock, "", "")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestWorktreeCommandUnknown(t *testing.T) {
	mock := &docker.MockCommander{}
	exitCode := WorktreeCommand(mock, "bogus", "")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestWorktreeCreateNoBranch(t *testing.T) {
	mock := &docker.MockCommander{}
	exitCode := WorktreeCommand(mock, "create", "")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestWorktreeCreateGitFail(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 1}, // git rev-parse --show-toplevel fails
		},
	}
	exitCode := WorktreeCommand(mock, "create", "feat")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestWorktreeRmNoBranch(t *testing.T) {
	mock := &docker.MockCommander{}
	exitCode := WorktreeCommand(mock, "rm", "")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestWorktreeRmGitRootFail(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 1}, // git rev-parse --show-toplevel fails
		},
	}
	exitCode := WorktreeCommand(mock, "rm", "feature")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestWorktreeRmMergedBranch(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			// 1. git rev-parse --show-toplevel
			{Stdout: "/tmp/repo\n", ExitCode: 0},
			// 2. git branch --merged HEAD (branch listed with + prefix)
			{Stdout: "* main\n+ feature\n", ExitCode: 0},
			// 3. git worktree remove
			{Stdout: "", ExitCode: 0},
			// 4. git branch -d feature
			{Stdout: "", ExitCode: 0},
		},
	}

	exitCode := WorktreeCommand(mock, "rm", "feature")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	// Verify branch was deleted with -d (not -D) since it was merged
	deleteBranchCall := mock.Calls[3]
	if deleteBranchCall.Args[1] != "-d" {
		t.Errorf("expected -d flag for merged branch, got %q", deleteBranchCall.Args[1])
	}
	if deleteBranchCall.Args[2] != "feature" {
		t.Errorf("expected branch name 'feature', got %q", deleteBranchCall.Args[2])
	}
}

func TestWorktreeRmUnmergedAbort(t *testing.T) {
	// Simulate unmerged branch with user declining confirmation via empty stdin
	origStdin := os.Stdin
	r, w, _ := os.Pipe()
	w.Write([]byte("n\n"))
	w.Close()
	os.Stdin = r
	defer func() { os.Stdin = origStdin }()

	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "/tmp/repo\n", ExitCode: 0}, // git rev-parse
			{Stdout: "* main\n", ExitCode: 0},    // git branch --merged (no feature)
		},
	}

	exitCode := WorktreeCommand(mock, "rm", "feature")
	if exitCode != 0 {
		t.Fatalf("expected exit 0 (aborted), got %d", exitCode)
	}
	// Should NOT have worktree remove or branch delete calls
	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 calls (rev-parse + branch --merged), got %d", len(mock.Calls))
	}
}

func TestWorktreePruneGitRootFail(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{ExitCode: 1}, // git rev-parse fails
		},
	}
	exitCode := WorktreeCommand(mock, "prune", "")
	if exitCode != 1 {
		t.Fatalf("expected exit 1, got %d", exitCode)
	}
}

func TestWorktreePruneNoMerged(t *testing.T) {
	mock := &docker.MockCommander{
		Results: []docker.MockResult{
			{Stdout: "/tmp/repo\n", ExitCode: 0}, // git rev-parse
			{Stdout: "* main\n", ExitCode: 0},    // git branch --merged
			{Stdout: "worktree /tmp/repo\nHEAD abc\nbranch refs/heads/main\n\n", ExitCode: 0}, // git worktree list --porcelain
		},
	}
	exitCode := WorktreeCommand(mock, "prune", "")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}
