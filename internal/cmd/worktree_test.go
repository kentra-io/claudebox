package cmd

import (
	"testing"

	"github.com/swarmhq/claudebox/internal/docker"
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
