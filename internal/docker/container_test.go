package docker

import (
	"strings"
	"testing"

	"kentra.io/claudebox/internal/config"
)

func TestCreateContainerArgs(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/projects/foo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        config.Defaults(),
	}

	err := CreateContainer(mock, opts)
	if err != nil {
		t.Fatal(err)
	}

	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(mock.Calls))
	}

	// Verify docker create args
	createCall := mock.Calls[0]
	args := strings.Join(createCall.Args, " ")

	checks := []string{
		"--name claudebox-abc123",
		"--network claudebox-net",
		"--label claudebox.managed=true",
		"--label claudebox.project-path=/projects/foo",
		"--label claudebox.worktree=main",
		"--entrypoint tail",
		"--cap-drop=ALL",
		"--cap-add=NET_RAW",
		"--security-opt=no-new-privileges",
		"--tmpfs /tmp:size=2g",
		"--cpus 2",
		"--memory 8g",
		"-v /projects/foo:/projects/foo",
		"-w /projects/foo",
		"-e DOCKER_HOST=tcp://claudebox-socket-proxy:2375",
		"-e CLAUDEBOX_CONTAINER_NAME=claudebox-abc123",
		"-e CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"claudebox-agent:latest -f /dev/null",
	}

	for _, check := range checks {
		if !strings.Contains(args, check) {
			t.Errorf("missing arg %q in: %s", check, args)
		}
	}

	// Verify docker start
	startCall := mock.Calls[1]
	if startCall.Args[0] != "start" || startCall.Args[1] != "claudebox-abc123" {
		t.Fatalf("expected docker start claudebox-abc123, got %v", startCall.Args)
	}
}

// TestCreateContainerSkillsPluginsOverlay covers the per-agent provisioning
// overlay (orchestration.md §8, agent-definition.md §5.1/§11.3): when a
// SkillsOverlayMount/PluginsOverlayMount is configured, they must be
// bind-mounted at <HostHome>/.claude/skills and <HostHome>/.claude/plugins —
// the same host-facing path the container's ~/.claude symlink resolves
// through — so they REPLACE the host operator's scope there.
func TestCreateContainerSkillsPluginsOverlay(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:                "claudebox-abc123",
		ImageName:           "claudebox-agent:latest",
		ProjectPath:         "/projects/foo",
		Worktree:            "main",
		ComposePrefix:       "claudebox-abc123",
		NetworkName:         "claudebox-net",
		HostHome:            "/Users/jony",
		ClaudeDirMount:      "/Users/jony/.claude",
		SkillsOverlayMount:  "/overlays/implementer/skills",
		PluginsOverlayMount: "/overlays/implementer/plugins",
		Config:              config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "-v /overlays/implementer/skills:/Users/jony/.claude/skills") {
		t.Errorf("missing skills overlay mount in: %s", args)
	}
	if !strings.Contains(args, "-v /overlays/implementer/plugins:/Users/jony/.claude/plugins") {
		t.Errorf("missing plugins overlay mount in: %s", args)
	}
}

// TestCreateContainerOverlayWithoutHostHome covers the fallback when
// HostHome is unset (no host ~/.claude bind at all): the overlay lands
// directly at the container's own /home/agent/.claude/{skills,plugins}.
func TestCreateContainerOverlayWithoutHostHome(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:               "claudebox-abc123",
		ImageName:          "claudebox-agent:latest",
		ProjectPath:        "/projects/foo",
		Worktree:           "main",
		ComposePrefix:      "claudebox-abc123",
		NetworkName:        "claudebox-net",
		SkillsOverlayMount: "/overlays/implementer/skills",
		Config:             config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "-v /overlays/implementer/skills:/home/agent/.claude/skills") {
		t.Errorf("missing skills overlay mount in: %s", args)
	}
}

// TestCreateContainerNoOverlayUnchanged is the DoD-4 regression: when no
// overlay/read-only paths are configured, no overlay/`:ro` flags are added at
// all — a plain box's args are unaffected by this change.
func TestCreateContainerNoOverlayUnchanged(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/projects/foo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		HostHome:      "/Users/jony",
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if strings.Contains(args, "/skills") || strings.Contains(args, "/plugins") || strings.Contains(args, ":ro") {
		t.Errorf("expected no overlay/readonly mounts when not configured, got: %s", args)
	}
}

// TestCreateContainerReadOnlyPaths covers the anti-tamper `:ro` rider
// (orchestration.md §5.3/§8): declared paths are mounted read-only over the
// RW worktree mount, without disturbing the worktree mount itself.
func TestCreateContainerReadOnlyPaths(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/projects/foo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		ReadOnlyPaths: []string{"/projects/foo/spec.md", "/projects/foo/tasks.md"},
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "-v /projects/foo/spec.md:/projects/foo/spec.md:ro") {
		t.Errorf("missing read-only spec.md mount in: %s", args)
	}
	if !strings.Contains(args, "-v /projects/foo/tasks.md:/projects/foo/tasks.md:ro") {
		t.Errorf("missing read-only tasks.md mount in: %s", args)
	}
	// The RW worktree mount must still be present and unaffected.
	if !strings.Contains(args, "-v /projects/foo:/projects/foo ") {
		t.Errorf("missing RW worktree mount in: %s", args)
	}
}

// TestCreateContainerSubmoduleMount covers a git submodule worktree: the
// common git dir lives under the superproject's .git/modules/<name>, which
// is outside the submodule's own worktree. Both the worktree and the git dir
// must be mounted so the container can see the checked-out files and resolve
// the .git file pointer.
func TestCreateContainerSubmoduleMount(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/super/sub",
		GitDir:        "/super/.git/modules/sub",
		WorktreeRoot:  "/super/sub",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "-v /super/sub:/super/sub") {
		t.Errorf("missing worktree mount in: %s", args)
	}
	if !strings.Contains(args, "-v /super/.git/modules/sub:/super/.git/modules/sub") {
		t.Errorf("missing git dir mount in: %s", args)
	}
	count := strings.Count(args, " -v ")
	if count != 2 {
		t.Errorf("expected 2 -v mounts, got %d in: %s", count, args)
	}
	if !strings.Contains(args, "-w /super/sub") {
		t.Errorf("missing worktree workdir in: %s", args)
	}
}

// TestCreateContainerExternalWorktreeMount covers the internal
// `<git-root>/.worktrees/<branch>` layout (and `git worktree add` targets
// generally): the shared .git directory lives at the main repo root, outside
// the linked worktree, so it must be mounted alongside the worktree itself.
func TestCreateContainerExternalWorktreeMount(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/repo/.worktrees/golang",
		GitDir:        "/repo/.git",
		WorktreeRoot:  "/repo/.worktrees/golang",
		Worktree:      "golang",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "-v /repo/.worktrees/golang:/repo/.worktrees/golang") {
		t.Errorf("missing worktree mount in: %s", args)
	}
	if !strings.Contains(args, "-v /repo/.git:/repo/.git") {
		t.Errorf("missing git dir mount in: %s", args)
	}
	if !strings.Contains(args, "-w /repo/.worktrees/golang") {
		t.Errorf("missing worktree workdir in: %s", args)
	}
}

// TestCreateContainerNormalRepoSingleMount covers the common case: a plain
// checkout where .git sits directly at the worktree root. The git dir is
// already covered by the worktree mount, so only one -v is needed.
func TestCreateContainerNormalRepoSingleMount(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/repo",
		GitDir:        "/repo/.git",
		WorktreeRoot:  "/repo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	count := strings.Count(args, " -v ")
	if count != 1 {
		t.Errorf("expected 1 -v mount, got %d in: %s", count, args)
	}
	if !strings.Contains(args, "-v /repo:/repo") {
		t.Errorf("missing worktree mount in: %s", args)
	}
}

// TestCreateContainerNoGitDir covers the non-git fallback: WorktreeRoot is
// empty (naming.WorktreeRoot failed, e.g. not in a git repo), so ProjectPath
// is mounted instead.
func TestCreateContainerNoGitDir(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/projects/foo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	count := strings.Count(args, " -v ")
	if count != 1 {
		t.Errorf("expected 1 -v mount, got %d in: %s", count, args)
	}
	if !strings.Contains(args, "-v /projects/foo:/projects/foo") {
		t.Errorf("missing project path mount in: %s", args)
	}
}

func TestIsSubpath(t *testing.T) {
	tests := []struct {
		name          string
		parent, child string
		want          bool
	}{
		{"equal paths", "/repo", "/repo", true},
		{"nested child", "/repo", "/repo/.git", true},
		{"deeper nested child", "/repo/.worktrees/golang", "/repo/.worktrees/golang/.claude", true},
		{"sibling outside parent", "/super/sub", "/super/.git/modules/sub", false},
		{"unrelated path", "/repo", "/other/.git", false},
		{"parent is prefix but not ancestor", "/repo", "/repository", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSubpath(tt.parent, tt.child); got != tt.want {
				t.Errorf("isSubpath(%q, %q) = %v, want %v", tt.parent, tt.child, got, tt.want)
			}
		})
	}
}

func TestIsRunningTrue(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{Stdout: "true\n", ExitCode: 0}},
	}
	if !IsRunning(mock, "test-container") {
		t.Fatal("expected true")
	}
}

func TestIsRunningFalse(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{Stdout: "false\n", ExitCode: 0}},
	}
	if IsRunning(mock, "test-container") {
		t.Fatal("expected false")
	}
}

func TestIsRunningNotFound(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 1}},
	}
	if IsRunning(mock, "missing") {
		t.Fatal("expected false for missing container")
	}
}

func TestContainerExists(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{Stdout: "abc123def\n", ExitCode: 0}},
	}
	if !ContainerExists(mock, "test-container") {
		t.Fatal("expected true for existing container")
	}
}

func TestContainerExistsNotFound(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 1}},
	}
	if ContainerExists(mock, "missing") {
		t.Fatal("expected false for missing container")
	}
}

func TestStartContainer(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 0}},
	}
	if err := StartContainer(mock, "test-container"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	args := mock.Calls[0].Args
	if args[0] != "start" || args[1] != "test-container" {
		t.Fatalf("expected docker start test-container, got %v", args)
	}
}

func TestStartContainerFail(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 1, Stderr: "no such container"}},
	}
	if err := StartContainer(mock, "missing"); err == nil {
		t.Fatal("expected error for failed start")
	}
}

func TestListContainersParsing(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{
			Stdout:   "claudebox-abc\tUp 5 minutes\t/projects/foo\tmain\nclaudebox-def\tExited (0)\t/projects/bar\tfeature\n",
			ExitCode: 0,
		}},
	}

	containers, err := ListContainers(mock)
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 2 {
		t.Fatalf("expected 2 containers, got %d", len(containers))
	}

	if containers[0].Name != "claudebox-abc" {
		t.Fatalf("name = %q", containers[0].Name)
	}
	if containers[0].Status != "Up 5 minutes" {
		t.Fatalf("status = %q", containers[0].Status)
	}
	if containers[1].Worktree != "feature" {
		t.Fatalf("worktree = %q", containers[1].Worktree)
	}
}

func TestListContainersEmpty(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{Stdout: "", ExitCode: 0}},
	}

	containers, err := ListContainers(mock)
	if err != nil {
		t.Fatal(err)
	}
	if containers != nil {
		t.Fatalf("expected nil, got %v", containers)
	}
}

func TestListContainersMalformedLines(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{
			Stdout:   "claudebox-abc\tUp 5 minutes\t/projects/foo\tmain\nmalformed-line\nclaudebox-def\tExited (0)\t/projects/bar\tfeature\n",
			ExitCode: 0,
		}},
	}

	containers, err := ListContainers(mock)
	if err != nil {
		t.Fatal(err)
	}
	if len(containers) != 2 {
		t.Fatalf("expected 2 containers (malformed line skipped), got %d", len(containers))
	}
	if containers[0].Name != "claudebox-abc" {
		t.Fatalf("first name = %q", containers[0].Name)
	}
	if containers[1].Name != "claudebox-def" {
		t.Fatalf("second name = %q", containers[1].Name)
	}
}

func TestDestroyContainer(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 0}},
	}
	err := DestroyContainer(mock, "test-container")
	if err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	args := mock.Calls[0].Args
	if args[0] != "rm" || args[1] != "-f" || args[2] != "test-container" {
		t.Fatalf("expected docker rm -f test-container, got %v", args)
	}
}

func TestDestroyContainerFail(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{{ExitCode: 1, Stderr: "no such container"}},
	}
	err := DestroyContainer(mock, "missing")
	if err == nil {
		t.Fatal("expected error for failed destroy")
	}
}

func TestCreateContainerTestcontainersEnabled(t *testing.T) {
	tc := true
	cfg := config.Defaults()
	cfg.Docker.Testcontainers = &tc

	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/projects/foo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        cfg,
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")

	checks := []string{
		"--label claudebox.allow-port-publish=true",
		"-e TESTCONTAINERS_HOST_OVERRIDE=host.docker.internal",
		"-e TESTCONTAINERS_RYUK_DISABLED=true",
		"--add-host=host.docker.internal:host-gateway",
	}

	for _, check := range checks {
		if !strings.Contains(args, check) {
			t.Errorf("missing arg %q in: %s", check, args)
		}
	}
}

func TestCreateContainerClaudeDirBindMount(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:           "claudebox-abc123",
		ImageName:      "claudebox-agent:latest",
		ProjectPath:    "/projects/foo",
		Worktree:       "main",
		ComposePrefix:  "claudebox-abc123",
		NetworkName:    "claudebox-net",
		HostHome:       "/Users/jony",
		ClaudeDirMount: "/Users/jony/.claude",
		Config:         config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "-v /Users/jony/.claude:/Users/jony/.claude") {
		t.Errorf("missing claude dir bind mount in: %s", args)
	}
	// Should have 2 -v mounts: project + claude dir
	count := strings.Count(args, " -v ")
	if count != 2 {
		t.Errorf("expected 2 -v mounts, got %d in: %s", count, args)
	}
}

func TestCreateContainerAgentsDirBindMount(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:           "claudebox-abc123",
		ImageName:      "claudebox-agent:latest",
		ProjectPath:    "/projects/foo",
		Worktree:       "main",
		ComposePrefix:  "claudebox-abc123",
		NetworkName:    "claudebox-net",
		HostHome:       "/Users/jony",
		ClaudeDirMount: "/Users/jony/.claude",
		AgentsDirMount: "/Users/jony/.agents",
		Config:         config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "-v /Users/jony/.agents:/Users/jony/.agents") {
		t.Errorf("missing agents dir bind mount in: %s", args)
	}
	// Should have 3 -v mounts: project + claude dir + agents dir
	count := strings.Count(args, " -v ")
	if count != 3 {
		t.Errorf("expected 3 -v mounts, got %d in: %s", count, args)
	}
}

func TestCreateContainerNoClaudeDirBindMount(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/projects/foo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")
	if strings.Contains(args, "/home/agent/.claude") {
		t.Errorf("should not contain claude dir mount when ClaudeDirMount is empty: %s", args)
	}
}

func TestCreateContainerTestcontainersDisabled(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // docker create
			{ExitCode: 0}, // docker start
		},
	}

	opts := ContainerOpts{
		Name:          "claudebox-abc123",
		ImageName:     "claudebox-agent:latest",
		ProjectPath:   "/projects/foo",
		Worktree:      "main",
		ComposePrefix: "claudebox-abc123",
		NetworkName:   "claudebox-net",
		Config:        config.Defaults(),
	}

	if err := CreateContainer(mock, opts); err != nil {
		t.Fatal(err)
	}

	args := strings.Join(mock.Calls[0].Args, " ")

	absent := []string{
		"claudebox.allow-port-publish",
		"TESTCONTAINERS_HOST_OVERRIDE",
		"TESTCONTAINERS_RYUK_DISABLED",
		"host.docker.internal:host-gateway",
	}

	for _, check := range absent {
		if strings.Contains(args, check) {
			t.Errorf("should not contain %q when testcontainers disabled, in: %s", check, args)
		}
	}
}
