package docker

import (
	"strings"
	"testing"
)

func TestHomeSymlinkProvisionerHappyPath(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0},
		},
	}

	p := &HomeSymlinkProvisioner{Cmd: mock, HostHome: "/Users/jony"}
	if err := p.Provision("test-container"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "ln -sfn") {
		t.Fatalf("should use ln -sfn: %s", args)
	}
	if !strings.Contains(args, "/Users/jony/.claude") {
		t.Fatalf("should reference host .claude path: %s", args)
	}
	if !strings.Contains(args, "/home/agent/.claude") {
		t.Fatalf("should create symlink at /home/agent/.claude: %s", args)
	}
	if strings.Contains(args, ".agents") {
		t.Fatalf("should not create .agents symlink when HasAgents is false: %s", args)
	}
}

func TestHomeSymlinkProvisionerWithAgents(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0},
		},
	}

	p := &HomeSymlinkProvisioner{Cmd: mock, HostHome: "/Users/jony", HasAgents: true}
	if err := p.Provision("test-container"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(mock.Calls))
	}
	args := strings.Join(mock.Calls[0].Args, " ")
	if !strings.Contains(args, "/Users/jony/.agents") {
		t.Fatalf("should reference host .agents path: %s", args)
	}
	if !strings.Contains(args, "/home/agent/.agents") {
		t.Fatalf("should create symlink at /home/agent/.agents: %s", args)
	}
}

func TestHomeSymlinkProvisionerNoopEmpty(t *testing.T) {
	mock := &MockCommander{}

	p := &HomeSymlinkProvisioner{Cmd: mock, HostHome: ""}
	if err := p.Provision("test-container"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls for empty home, got %d", len(mock.Calls))
	}
}

func TestHomeSymlinkProvisionerNoopSameHome(t *testing.T) {
	mock := &MockCommander{}

	p := &HomeSymlinkProvisioner{Cmd: mock, HostHome: "/home/agent"}
	if err := p.Provision("test-container"); err != nil {
		t.Fatal(err)
	}
	if len(mock.Calls) != 0 {
		t.Fatalf("expected 0 calls when host home matches container home, got %d", len(mock.Calls))
	}
}

func TestHomeSymlinkProvisionerFail(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 1, Stderr: "some error"},
		},
	}

	p := &HomeSymlinkProvisioner{Cmd: mock, HostHome: "/Users/jony"}
	err := p.Provision("test-container")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "home symlink") {
		t.Fatalf("wrong error: %v", err)
	}
}
