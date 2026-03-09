package docker

import (
	"strings"
	"testing"

	"github.com/swarmhq/claudebox/internal/config"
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
