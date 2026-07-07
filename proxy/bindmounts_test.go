package main

import "testing"

// These tests exercise decideNestedBindMounts and collectBindSources — the
// pure, side-effect-free core of the -allownestedbox enforcement. They have
// no Docker/HTTP dependency, so they're the part of this change that is
// genuinely testable without a live socket.
//
// NOTE: this package (proxy/) has its own go.mod solely to exclude it from
// the parent claudebox Go module — it's not a standalone buildable/testable
// package locally, because its other files (handlehttprequest.go, etc.)
// reference symbols (cfg, socketProxy, readAndRestoreBody, ...) that only
// exist once these files are overlaid onto a full checkout of
// github.com/wollomatic/socket-proxy (see proxy/Dockerfile). `go test
// ./proxy/...` from this repo will fail to build for that reason, same as
// `go build`/`go vet` already do today. These tests were verified to pass by
// overlaying proxy/*.go onto a fresh clone of wollomatic/socket-proxy (the
// exact same overlay the Dockerfile performs) and running `go test ./...`
// there — see the PR description for the transcript.

func TestDecideNestedBindMounts_LabelsAllowedWhenProjectPathMatches(t *testing.T) {
	labels := map[string]string{
		"claudebox.managed":        "true",
		"claudebox.project-path":   "/Users/jony/code/kentra/harness",
		"claudebox.compose-prefix": "claudebox-abc123",
		"claudebox.worktree":       "main",
	}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", nil, labels, nil)
	if err != nil {
		t.Fatalf("expected labels matching requester's own project to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_ForgedProjectPathRejected(t *testing.T) {
	labels := map[string]string{
		"claudebox.project-path": "/Users/jony/code/some-other-project",
	}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", nil, labels, nil)
	if err == nil {
		t.Fatal("expected a forged claudebox.project-path (different project) to be rejected")
	}
}

func TestDecideNestedBindMounts_ProjectPathLabelCaseInsensitive(t *testing.T) {
	labels := map[string]string{
		"Claudebox.Project-Path": "/Users/jony/code/kentra/harness",
	}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", nil, labels, nil)
	if err != nil {
		t.Fatalf("expected case-insensitive label match to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_BindWithinOwnProjectAllowed(t *testing.T) {
	bindSources := []string{"/Users/jony/code/kentra/harness/.worktrees/foo"}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", nil, nil, bindSources)
	if err != nil {
		t.Fatalf("expected bind mount within requester's own project to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_BindWithinRequesterMountAllowed(t *testing.T) {
	// This is the load-bearing case for the whole feature: ~/.claude and
	// ~/.agents are OUTSIDE the project directory, but they ARE already
	// mounted into the requester's own container. The sibling must be
	// allowed to receive the exact same mounts — but nothing more.
	requesterMounts := []string{
		"/Users/jony/code/kentra/harness",
		"/Users/jony/.claude",
		"/Users/jony/.agents",
	}
	bindSources := []string{
		"/Users/jony/code/kentra/harness/.worktrees/foo",
		"/Users/jony/.claude",
		"/Users/jony/.agents",
	}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", requesterMounts, nil, bindSources)
	if err != nil {
		t.Fatalf("expected bind mounts matching requester's own mounts to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_BindSubpathOfRequesterMountAllowed(t *testing.T) {
	requesterMounts := []string{"/Users/jony/.claude"}
	bindSources := []string{"/Users/jony/.claude/skills"}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", requesterMounts, nil, bindSources)
	if err != nil {
		t.Fatalf("expected subpath of requester's own mount to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_NewHostPathNeverExposed(t *testing.T) {
	// The core non-escalation guarantee: a bind mount source that is
	// neither within the requester's project NOR a subpath of one of the
	// requester's own existing mounts must be rejected — a sibling can never
	// be handed a NEW host path the requester didn't already have.
	requesterMounts := []string{
		"/Users/jony/code/kentra/harness",
		"/Users/jony/.claude",
	}
	bindSources := []string{"/etc/shadow"}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", requesterMounts, nil, bindSources)
	if err == nil {
		t.Fatal("expected a host path outside project+mounts to be rejected")
	}
}

func TestDecideNestedBindMounts_PrefixAttackRejected(t *testing.T) {
	// /Users/jony/.claude-evil must not be treated as a subpath of
	// /Users/jony/.claude via naive string-prefix matching.
	requesterMounts := []string{"/Users/jony/.claude"}
	bindSources := []string{"/Users/jony/.claude-evil"}

	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", requesterMounts, nil, bindSources)
	if err == nil {
		t.Fatal("expected prefix-attack path to be rejected")
	}
}

func TestDecideNestedBindMounts_NoLabelsNoBindsAllowed(t *testing.T) {
	err := decideNestedBindMounts("/Users/jony/code/kentra/harness", nil, nil, nil)
	if err != nil {
		t.Fatalf("expected no-op request to be allowed, got: %v", err)
	}
}

func TestIsSubpathOfAnyMount(t *testing.T) {
	mounts := []string{"/Users/jony/code/kentra/harness", "/Users/jony/.claude"}

	tests := []struct {
		name  string
		child string
		want  bool
	}{
		{"exact match", "/Users/jony/.claude", true},
		{"subdirectory", "/Users/jony/.claude/skills", true},
		{"other mount subdirectory", "/Users/jony/code/kentra/harness/.worktrees/foo", true},
		{"prefix attack", "/Users/jony/.claude-evil", false},
		{"unrelated path", "/etc/shadow", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isSubpathOfAnyMount(tt.child, mounts); got != tt.want {
				t.Errorf("isSubpathOfAnyMount(%q) = %v, want %v", tt.child, got, tt.want)
			}
		})
	}
}

func TestCollectBindSources(t *testing.T) {
	req := bindMountCreateRequest{
		HostConfig: &bindMountHostConfig{
			Binds: []string{
				"/Users/jony/.claude:/home/agent/.claude:rw",
				"named-volume:/data",
			},
		},
		Mounts: []bindMountSpec{
			{Type: "bind", Source: "/Users/jony/.agents"},
			{Type: "volume", Source: "should-be-ignored"},
		},
	}

	got := collectBindSources(req)
	want := map[string]bool{
		"/Users/jony/.claude": true,
		"/Users/jony/.agents": true,
	}

	if len(got) != len(want) {
		t.Fatalf("collectBindSources() = %v, want keys %v", got, want)
	}
	for _, src := range got {
		if !want[src] {
			t.Errorf("unexpected bind source %q", src)
		}
	}
}
