package naming

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestComputeHash(t *testing.T) {
	// Verify SHA256 hash matches expected output
	input := "/Users/alice/code/project:main"
	h := sha256.Sum256([]byte(input))
	expected := fmt.Sprintf("%x", h)[:12]

	got := computeHash("/Users/alice/code/project", "main")
	if got != expected {
		t.Fatalf("computeHash mismatch: got %q, want %q", got, expected)
	}
}

func TestContainerName(t *testing.T) {
	name := ContainerName("/projects/foo", "main")
	if name[:10] != "claudebox-" {
		t.Fatalf("expected prefix 'claudebox-', got %q", name)
	}
	if len(name) != 22 { // "claudebox-" (10) + hash (12)
		t.Fatalf("expected length 22, got %d: %q", len(name), name)
	}
}

func TestContainerNameDefaultWorktree(t *testing.T) {
	withMain := ContainerName("/projects/foo", "main")
	withEmpty := ContainerName("/projects/foo", "")
	if withMain != withEmpty {
		t.Fatalf("empty worktree should default to 'main': %q != %q", withMain, withEmpty)
	}
}

func TestContainerNameDifferentWorktrees(t *testing.T) {
	a := ContainerName("/projects/foo", "main")
	b := ContainerName("/projects/foo", "feature")
	if a == b {
		t.Fatal("different worktrees should produce different names")
	}
}

func TestComposePrefix(t *testing.T) {
	// ComposePrefix uses the same algorithm as ContainerName
	name := ContainerName("/projects/foo", "main")
	prefix := ComposePrefix("/projects/foo", "main")
	if name != prefix {
		t.Fatalf("ContainerName and ComposePrefix should match: %q != %q", name, prefix)
	}
}

func TestResolveGitDir(t *testing.T) {
	tests := []struct {
		rawGitDir, baseDir, want string
	}{
		{"/repo/.git", "/repo", "/repo/.git"},
		{".git", "/repo", "/repo/.git"},
		{"../../.git", "/repo/.worktrees/feat", "/repo/.git"},
	}
	for _, tt := range tests {
		got := resolveGitDir(tt.rawGitDir, tt.baseDir)
		if got != tt.want {
			t.Errorf("resolveGitDir(%q, %q) = %q, want %q", tt.rawGitDir, tt.baseDir, got, tt.want)
		}
	}
}

func TestProjectImageName(t *testing.T) {
	name := ProjectImageName("/projects/foo")
	if !strings.HasPrefix(name, "claudebox-project-") {
		t.Fatalf("expected prefix 'claudebox-project-', got %q", name)
	}
	if !strings.HasSuffix(name, ":latest") {
		t.Fatalf("expected suffix ':latest', got %q", name)
	}
	// "claudebox-project-" (18) + hash (12) + ":latest" (7) = 37
	if len(name) != 37 {
		t.Fatalf("expected length 37, got %d: %q", len(name), name)
	}
}

func TestProjectImageNameDeterministic(t *testing.T) {
	a := ProjectImageName("/projects/foo")
	b := ProjectImageName("/projects/foo")
	if a != b {
		t.Fatalf("ProjectImageName should be deterministic: %q != %q", a, b)
	}
}

func TestProjectImageNameDifferentPaths(t *testing.T) {
	a := ProjectImageName("/projects/foo")
	b := ProjectImageName("/projects/bar")
	if a == b {
		t.Fatal("different paths should produce different names")
	}
}

func TestCanonicalProjectRootNonGit(t *testing.T) {
	// Outside a git repo, falls back to input path
	got := CanonicalProjectRoot("/tmp/not-a-repo")
	if got != "/tmp/not-a-repo" {
		t.Fatalf("expected fallback to input, got %q", got)
	}
}

func TestDetectFromPaths(t *testing.T) {
	tests := []struct {
		gitRoot, cwd, want string
	}{
		{"/repo", "/repo", "main"},
		{"/repo", "/repo/.worktrees/feature", "feature"},
		{"/repo", "/other/path/branch-x", "branch-x"},
	}
	for _, tt := range tests {
		got := detectFromPaths(tt.gitRoot, tt.cwd)
		if got != tt.want {
			t.Errorf("detectFromPaths(%q, %q) = %q, want %q", tt.gitRoot, tt.cwd, got, tt.want)
		}
	}
}
