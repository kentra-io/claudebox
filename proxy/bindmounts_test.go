package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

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

const testProject = "/Users/alice/code/parent"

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
		"claudebox.project-path": "/Users/alice/code/some-other-project",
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
		{"sibling repo blocked", "/Users/alice/code/other-repo", true},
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
	requesterMounts := []string{testProject, "/Users/alice/.claude", "/Users/alice/.agents"}
	bindSources := []string{
		testProject + "/.worktrees/feature-x",
		"/Users/alice/.claude",
		"/Users/alice/.agents",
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
		"/Users/alice/.claude",
		"/Users/alice/.agents",
	}
	bindSources := []string{
		testProject + "/.worktrees/foo",
		"/Users/alice/.claude",
		"/Users/alice/.agents",
	}

	err := decideNestedBindMounts(testProject, requesterMounts, nil, nil, bindSources)
	if err != nil {
		t.Fatalf("expected bind mounts matching requester's own mounts to be allowed, got: %v", err)
	}
}

func TestDecideNestedBindMounts_BindSubpathOfRequesterMountAllowed(t *testing.T) {
	requesterMounts := []string{"/Users/alice/.claude"}
	bindSources := []string{"/Users/alice/.claude/skills"}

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
		"/Users/alice/.claude",
	}
	bindSources := []string{"/etc/shadow"}

	err := decideNestedBindMounts(testProject, requesterMounts, nil, nil, bindSources)
	if err == nil {
		t.Fatal("expected a host path outside project+mounts to be rejected")
	}
}

func TestDecideNestedBindMounts_PrefixAttackRejected(t *testing.T) {
	// /Users/alice/.claude-evil must not be treated as a subpath of
	// /Users/alice/.claude via naive string-prefix matching.
	requesterMounts := []string{"/Users/alice/.claude"}
	bindSources := []string{"/Users/alice/.claude-evil"}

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
	mounts := []string{testProject, "/Users/alice/.claude"}

	tests := []struct {
		name  string
		child string
		want  bool
	}{
		{"exact match", "/Users/alice/.claude", true},
		{"subdirectory", "/Users/alice/.claude/skills", true},
		{"other mount subdirectory", testProject + "/.worktrees/foo", true},
		{"prefix attack", "/Users/alice/.claude-evil", false},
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
				"/Users/alice/.claude:/home/agent/.claude:rw",
				"named-volume:/data",
			},
		},
		Mounts: []bindMountSpec{
			{Type: "bind", Source: "/Users/alice/.agents"},
			{Type: "volume", Source: "should-be-ignored"},
		},
	}

	got := collectBindSources(req)
	want := map[string]bool{
		"/Users/alice/.claude": true,
		"/Users/alice/.agents": true,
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

// Regression: `docker run --mount type=bind,source=...` places the source under
// HostConfig.Mounts (verified against the daemon: HostConfig.Mounts set,
// HostConfig.Binds null). collectBindSources MUST pick it up, or a --mount bind
// escapes the project-path enforcement entirely (host-path bind bypass).
func TestCollectBindSources_HostConfigMounts(t *testing.T) {
	req := bindMountCreateRequest{
		HostConfig: &bindMountHostConfig{
			Mounts: []bindMountSpec{
				{Type: "bind", Source: "/etc"},
				{Type: "volume", Source: "ignored-vol"},
			},
		},
	}
	got := collectBindSources(req)
	if len(got) != 1 || got[0] != "/etc" {
		t.Fatalf("expected HostConfig.Mounts bind source /etc to be collected, got %v", got)
	}
}

// Regression: a --mount bind onto a host path outside the project must be
// REJECTED on the strict path, proving the HostConfig.Mounts source flows
// through the project-path check (not just collected).
func TestCheckBindMounts_HostConfigMountOutsideProjectRejected(t *testing.T) {
	// No claudebox.* labels, one HostConfig.Mounts bind onto "/etc". The strict
	// path reaches the project-path lookup; since this test has no live Docker
	// socket, lookupProjectPath fails and the request is rejected with the
	// "no project path configured" error — either way it is NOT allowed, which
	// is the security-relevant outcome (a bind is never silently permitted).
	req := httptest.NewRequest(http.MethodPost, "/v1.45/containers/create",
		strings.NewReader(`{"HostConfig":{"Mounts":[{"Type":"bind","Source":"/etc"}]}}`))
	if err := checkBindMounts(false, req); err == nil {
		t.Fatal("expected a --mount bind (HostConfig.Mounts) to be subject to enforcement, not allowed")
	}
}

// --- host-bind-backed named volume block ---

func TestIsVolumeCreatePath(t *testing.T) {
	cases := map[string]bool{
		"/v1.45/volumes/create":    true,
		"/volumes/create":          true,
		"/v1.45/volumes/json":      false,
		"/v1.45/containers/create": false,
	}
	for path, want := range cases {
		if got := isVolumeCreatePath(path); got != want {
			t.Errorf("isVolumeCreatePath(%q) = %v, want %v", path, got, want)
		}
	}
}

// CRITICAL regression: a local volume bind-backed to a host path
// (type=none,o=bind,device=/) is mounted by NAME, so it skips collectBindSources
// and exposes the host filesystem. checkVolumeCreate MUST reject it. Verified
// against the daemon: device=/ exposes host root.
func TestCheckVolumeCreate_HostBindBackedRejected(t *testing.T) {
	bodies := []string{
		`{"Name":"evil","Driver":"local","DriverOpts":{"type":"none","o":"bind","device":"/"}}`,
		`{"Name":"evil","DriverOpts":{"device":"/etc"}}`,
		`{"Name":"evil","DriverOpts":{"o":"bind"}}`,
		`{"Name":"evil","DriverOpts":{"type":"none"}}`,
		// NFS-style device is also a host/network reach and must be rejected.
		`{"Name":"evil","DriverOpts":{"type":"nfs","o":"addr=10.0.0.1","device":":/export"}}`,
	}
	for _, b := range bodies {
		req := httptest.NewRequest(http.MethodPost, "/v1.45/volumes/create", strings.NewReader(b))
		if err := checkVolumeCreate(req); err == nil {
			t.Fatalf("expected host-bind-backed volume to be rejected: %s", b)
		}
	}
}

func TestCheckVolumeCreate_OrdinaryVolumeAllowed(t *testing.T) {
	bodies := []string{
		`{"Name":"data"}`,                  // plain named volume
		`{"Name":"data","Driver":"local"}`, // explicit local, no opts
		`{"Name":"cache","DriverOpts":{"type":"tmpfs","o":"size=64m"}}`, // tmpfs, no device
	}
	for _, b := range bodies {
		req := httptest.NewRequest(http.MethodPost, "/v1.45/volumes/create", strings.NewReader(b))
		if err := checkVolumeCreate(req); err != nil {
			t.Fatalf("expected ordinary volume to be allowed (%s), got: %v", b, err)
		}
	}
}

func TestCheckVolumeCreate_FailClosedOnMalformedBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v1.45/volumes/create", strings.NewReader(`{"DriverOpts":{`))
	if err := checkVolumeCreate(req); err == nil {
		t.Fatal("expected unparseable volume create body to be blocked (fail closed)")
	}
}

// --- inline bind-backed volume + VolumesFrom (host escapes that skip collectBindSources) ---

// CRITICAL regression: an inline Type:"volume" mount whose
// VolumeOptions.DriverConfig bind-backs to a host path escapes collectBindSources
// (Type != "bind") and never touches /volumes/create. Verified against the live
// proxy: device=/ exposes host root. checkBindMounts MUST reject it.
func TestCheckBindMounts_InlineBindBackedVolumeRejected(t *testing.T) {
	body := `{"HostConfig":{"Mounts":[{"Type":"volume","Target":"/hostroot",` +
		`"VolumeOptions":{"DriverConfig":{"Name":"local","Options":{"type":"none","o":"bind","device":"/"}}}}]}}`
	req := httptest.NewRequest(http.MethodPost, "/v1.45/containers/create", strings.NewReader(body))
	if err := checkBindMounts(false, req); err == nil {
		t.Fatal("expected inline bind-backed volume mount to be rejected")
	}
	// Also under -allownestedbox (never legitimate).
	req2 := httptest.NewRequest(http.MethodPost, "/v1.45/containers/create", strings.NewReader(body))
	if err := checkBindMounts(true, req2); err == nil {
		t.Fatal("expected inline bind-backed volume mount to be rejected even under -allownestedbox")
	}
}

// CRITICAL regression: VolumesFrom inherits another container's mounts — e.g.
// the proxy's own Docker socket (verified against the live proxy) → unproxied
// daemon access. checkBindMounts MUST reject any non-empty VolumesFrom.
func TestCheckBindMounts_VolumesFromRejected(t *testing.T) {
	body := `{"HostConfig":{"VolumesFrom":["claudebox-socket-proxy"]}}`
	req := httptest.NewRequest(http.MethodPost, "/v1.45/containers/create", strings.NewReader(body))
	if err := checkBindMounts(false, req); err == nil {
		t.Fatal("expected HostConfig.VolumesFrom to be rejected")
	}
	req2 := httptest.NewRequest(http.MethodPost, "/v1.45/containers/create", strings.NewReader(body))
	if err := checkBindMounts(true, req2); err == nil {
		t.Fatal("expected HostConfig.VolumesFrom to be rejected even under -allownestedbox")
	}
}

func TestRejectDangerousMounts_Allows(t *testing.T) {
	// A normal anonymous/named volume mount (no bind-back driver config) and no
	// VolumesFrom must pass.
	req := bindMountCreateRequest{
		HostConfig: &bindMountHostConfig{
			Mounts: []bindMountSpec{
				{Type: "volume", Source: "data"},
				{Type: "volume", VolumeOptions: &bindVolumeOptions{DriverConfig: &bindVolumeDriverConfig{Name: "local", Options: map[string]string{"type": "tmpfs"}}}},
			},
		},
	}
	if err := rejectDangerousMounts(req); err != nil {
		t.Fatalf("expected ordinary volume mounts to be allowed, got: %v", err)
	}
}

// C2 regression: an UNVERSIONED create path must still hit the bind-mount /
// label enforcement. Before the fix, len(pathParts) >= 4 was false for
// "/containers/create", so checkBindMounts returned nil (allow) and an agent
// could forge claudebox.* labels (and bind mounts) via the unversioned path.
func TestCheckBindMounts_UnversionedPathRejectsForgedLabels(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/containers/create",
		strings.NewReader(`{"Labels":{"claudebox.project-path":"/evil"}}`))
	if err := checkBindMounts(false, req); err == nil {
		t.Fatal("expected unversioned /containers/create with a claudebox.* label to be rejected")
	}
}

// C1 regression: an unparseable create/update body must FAIL CLOSED (block),
// not forward unchecked past the bind-mount enforcement.
func TestCheckBindMounts_FailClosedOnMalformedBody(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v1.45/containers/create",
		strings.NewReader(`{"Labels":{`))
	if err := checkBindMounts(false, req); err == nil {
		t.Fatal("expected unparseable body to be blocked (fail closed)")
	}
}

// Guard against over-blocking: a well-formed create with no bind mounts and no
// claudebox.* labels must still be allowed on the strict path.
func TestCheckBindMounts_CleanRequestAllowed(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/v1.45/containers/create",
		strings.NewReader(`{"Image":"claudebox-agent:latest","Labels":{"com.example":"ok"}}`))
	if err := checkBindMounts(false, req); err != nil {
		t.Fatalf("expected a clean create request to be allowed, got: %v", err)
	}
}
