package main

import "testing"

// These tests exercise decideNestedBindMounts, isTruthyLabel,
// isSubpathOfAnyMount and collectBindSources — the pure, side-effect-free
// core of the -allownestedbox enforcement. They have no Docker/HTTP
// dependency, so they're the part of this change that is genuinely testable
// without a live socket.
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

const testProject = "/Users/jony/code/kentra/harness"

func TestDecideNestedBindMounts_LabelsAllowedWhenProjectPathMatches(t *testing.T) {
	labels := map[string]string{
		"claudebox.managed":        "true",
		"claudebox.project-path":   testProject,
		"claudebox.compose-prefix": "claudebox-abc123",
		"claudebox.worktree":       "main",
	}

	err := decideNestedBindMounts(testProject, nil, nil, labels, nil)
	if err != nil {
		t.Fatalf("expected labels matching requester's own project to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_ForgedProjectPathRejected(t *testing.T) {
	labels := map[string]string{
		"claudebox.project-path": "/Users/jony/code/some-other-project",
	}

	err := decideNestedBindMounts(testProject, nil, nil, labels, nil)
	if err == nil {
		t.Fatal("expected a forged claudebox.project-path (different project) to be rejected")
	}
}

// TestDecideNestedBindMounts_ProjectPathSubpathRule is the table-driven
// regression test for the Option A subpath relaxation of rule 1: change-boxes
// run in git worktrees under the project (e.g.
// "<project>/.worktrees/change-a"), which is a SUBPATH of the requester's own
// project path, never an exact match. Reproduced live: `cb worktree create` →
// `cb run` → 403 "project-path label …/.worktrees/… does not match
// requester's own project path …" before this fix.
func TestDecideNestedBindMounts_ProjectPathSubpathRule(t *testing.T) {
	tests := []struct {
		name      string
		labelPath string
		wantErr   bool
	}{
		{"exact match allowed", testProject, false},
		{"worktree subpath allowed", testProject + "/.worktrees/change-a", false},
		{"nested worktree subpath allowed", testProject + "/.worktrees/change-a/deeply/nested", false},
		{"outside project (tmp) blocked", "/tmp/nested-smoke", true},
		{"sibling repo blocked", "/Users/jony/code/other-repo", true},
		{"prefix-attack sibling blocked", testProject + "-evil", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			labels := map[string]string{"claudebox.project-path": tt.labelPath}
			err := decideNestedBindMounts(testProject, nil, nil, labels, nil)
			if tt.wantErr && err == nil {
				t.Fatalf("expected claudebox.project-path %q to be rejected against requester project %q", tt.labelPath, testProject)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("expected claudebox.project-path %q to be allowed against requester project %q, got: %v", tt.labelPath, testProject, err)
			}
		})
	}
}

func TestDecideNestedBindMounts_ProjectPathLabelCaseInsensitive(t *testing.T) {
	labels := map[string]string{
		"Claudebox.Project-Path": testProject,
	}

	err := decideNestedBindMounts(testProject, nil, nil, labels, nil)
	if err != nil {
		t.Fatalf("expected case-insensitive label match to be allowed, got: %v", err)
	}
}

// --- claudebox.allow-port-publish privilege gate ---

func TestDecideNestedBindMounts_PortPublishForgedByUnprivilegedRequesterRejected(t *testing.T) {
	// Requester does NOT hold the port-publish privilege. A sibling that
	// claims claudebox.allow-port-publish=true would escape -droppublishports
	// and bind host ports the requester itself cannot — must be REJECTED.
	requesterLabels := map[string]string{
		"claudebox.managed":      "true",
		"claudebox.project-path": testProject,
	}
	siblingLabels := map[string]string{
		"claudebox.project-path":       testProject,
		"claudebox.allow-port-publish": "true",
	}

	err := decideNestedBindMounts(testProject, nil, requesterLabels, siblingLabels, nil)
	if err == nil {
		t.Fatal("expected port-publish forgery by an unprivileged requester to be rejected")
	}
}

func TestDecideNestedBindMounts_PortPublishAllowedWhenRequesterHoldsIt(t *testing.T) {
	// Requester DOES hold the privilege (e.g. testcontainers-enabled box).
	// A sibling inheriting it is not an escalation — must be ALLOWED.
	requesterLabels := map[string]string{
		"claudebox.project-path":       testProject,
		"claudebox.allow-port-publish": "true",
	}
	siblingLabels := map[string]string{
		"claudebox.project-path":       testProject,
		"claudebox.allow-port-publish": "true",
	}

	err := decideNestedBindMounts(testProject, nil, requesterLabels, siblingLabels, nil)
	if err != nil {
		t.Fatalf("expected sibling to inherit port-publish when requester holds it, got: %v", err)
	}
}

func TestDecideNestedBindMounts_PortPublishTruthyVariantsRejected(t *testing.T) {
	// Gate must be conservative: any truthy spelling from an unprivileged
	// requester is rejected, not just the exact "true".
	requesterLabels := map[string]string{"claudebox.project-path": testProject}
	for _, val := range []string{"true", "TRUE", "1", "yes", "on", " true "} {
		siblingLabels := map[string]string{
			"claudebox.project-path":       testProject,
			"claudebox.allow-port-publish": val,
		}
		if err := decideNestedBindMounts(testProject, nil, requesterLabels, siblingLabels, nil); err == nil {
			t.Fatalf("expected truthy port-publish value %q to be rejected for unprivileged requester", val)
		}
	}
}

func TestDecideNestedBindMounts_PortPublishFalsyAllowed(t *testing.T) {
	// A non-truthy allow-port-publish grants no privilege, so it's harmless
	// even from an unprivileged requester.
	requesterLabels := map[string]string{"claudebox.project-path": testProject}
	siblingLabels := map[string]string{
		"claudebox.project-path":       testProject,
		"claudebox.allow-port-publish": "false",
	}

	err := decideNestedBindMounts(testProject, nil, requesterLabels, siblingLabels, nil)
	if err != nil {
		t.Fatalf("expected non-truthy port-publish to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_LegitSiblingDifferentWorktreeAllowed(t *testing.T) {
	// Happy path (must not regress): a legitimate sibling for a DIFFERENT
	// worktree of the SAME project has a different worktree label and a
	// different deterministic compose-prefix. project-path still matches, so
	// it must be ALLOWED even though worktree/compose-prefix differ from the
	// requester's.
	requesterLabels := map[string]string{
		"claudebox.managed":        "true",
		"claudebox.project-path":   testProject,
		"claudebox.compose-prefix": "claudebox-main000000",
		"claudebox.worktree":       "main",
	}
	siblingLabels := map[string]string{
		"claudebox.managed":        "true",
		"claudebox.project-path":   testProject,
		"claudebox.compose-prefix": "claudebox-feat11111111",
		"claudebox.worktree":       "feature-x",
	}
	requesterMounts := []string{testProject, "/Users/jony/.claude", "/Users/jony/.agents"}
	bindSources := []string{
		testProject + "/.worktrees/feature-x",
		"/Users/jony/.claude",
		"/Users/jony/.agents",
	}

	err := decideNestedBindMounts(testProject, requesterMounts, requesterLabels, siblingLabels, bindSources)
	if err != nil {
		t.Fatalf("expected legit sibling with different worktree/compose-prefix to be allowed, got: %v", err)
	}
}

// --- bind mount non-escalation ---

func TestDecideNestedBindMounts_BindWithinOwnProjectAllowed(t *testing.T) {
	bindSources := []string{testProject + "/.worktrees/foo"}

	err := decideNestedBindMounts(testProject, nil, nil, nil, bindSources)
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
		testProject,
		"/Users/jony/.claude",
		"/Users/jony/.agents",
	}
	bindSources := []string{
		testProject + "/.worktrees/foo",
		"/Users/jony/.claude",
		"/Users/jony/.agents",
	}

	err := decideNestedBindMounts(testProject, requesterMounts, nil, nil, bindSources)
	if err != nil {
		t.Fatalf("expected bind mounts matching requester's own mounts to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_BindSubpathOfRequesterMountAllowed(t *testing.T) {
	requesterMounts := []string{"/Users/jony/.claude"}
	bindSources := []string{"/Users/jony/.claude/skills"}

	err := decideNestedBindMounts(testProject, requesterMounts, nil, nil, bindSources)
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
		testProject,
		"/Users/jony/.claude",
	}
	bindSources := []string{"/etc/shadow"}

	err := decideNestedBindMounts(testProject, requesterMounts, nil, nil, bindSources)
	if err == nil {
		t.Fatal("expected a host path outside project+mounts to be rejected")
	}
}

func TestDecideNestedBindMounts_PrefixAttackRejected(t *testing.T) {
	// /Users/jony/.claude-evil must not be treated as a subpath of
	// /Users/jony/.claude via naive string-prefix matching.
	requesterMounts := []string{"/Users/jony/.claude"}
	bindSources := []string{"/Users/jony/.claude-evil"}

	err := decideNestedBindMounts(testProject, requesterMounts, nil, nil, bindSources)
	if err == nil {
		t.Fatal("expected prefix-attack path to be rejected")
	}
}

func TestDecideNestedBindMounts_NoLabelsNoBindsAllowed(t *testing.T) {
	err := decideNestedBindMounts(testProject, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("expected no-op request to be allowed, got: %v", err)
	}
}

func TestIsTruthyLabel(t *testing.T) {
	tests := []struct {
		val  string
		want bool
	}{
		{"true", true},
		{"TRUE", true},
		{"True", true},
		{"1", true},
		{"yes", true},
		{"on", true},
		{" true ", true},
		{"false", false},
		{"0", false},
		{"", false},
		{"nope", false},
	}
	for _, tt := range tests {
		if got := isTruthyLabel(tt.val); got != tt.want {
			t.Errorf("isTruthyLabel(%q) = %v, want %v", tt.val, got, tt.want)
		}
	}
}

func TestIsSubpathOfAnyMount(t *testing.T) {
	mounts := []string{testProject, "/Users/jony/.claude"}

	tests := []struct {
		name  string
		child string
		want  bool
	}{
		{"exact match", "/Users/jony/.claude", true},
		{"subdirectory", "/Users/jony/.claude/skills", true},
		{"other mount subdirectory", testProject + "/.worktrees/foo", true},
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
