package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// These tests exercise decideNestedHostConfig, decideUnsafeStrict, and the
// cap/securityOpt subset helpers — the pure, side-effect-free core of the
// -allownestedbox HostConfig relaxation. Like bindmounts_test.go they have no
// Docker/HTTP dependency (the socket-touching lookupRequesterHostConfig is not
// exercised here), so they run under the same overlay-onto-wollomatic harness:
// `go test ./...` after copying proxy/*.go onto a fresh clone of
// wollomatic/socket-proxy (the exact overlay the Dockerfile performs).

// --- decideNestedHostConfig: CapAdd subset-of-requester ---

func TestDecideNestedHostConfig_CapSubsetAllowed(t *testing.T) {
	// The load-bearing happy path: cb hardens every box with
	// --cap-drop=ALL --cap-add=NET_RAW, so a legitimate sibling requests
	// exactly NET_RAW, which the requester holds. MUST be allowed.
	requesterCaps := []string{"NET_RAW"}
	hc := &unsafeHostConfig{CapAdd: []string{"NET_RAW"}}

	if err := decideNestedHostConfig(hc, requesterCaps, nil); err != nil {
		t.Fatalf("expected sibling cap ⊆ requester to be allowed, got: %v", err)
	}
}

func TestDecideNestedHostConfig_CapSupersetRejected(t *testing.T) {
	// Sibling asks for a capability the requester does not hold (SYS_ADMIN vs
	// requester's NET_RAW only) — escalation, MUST be rejected.
	requesterCaps := []string{"NET_RAW"}
	hc := &unsafeHostConfig{CapAdd: []string{"NET_RAW", "SYS_ADMIN"}}

	if err := decideNestedHostConfig(hc, requesterCaps, nil); err == nil {
		t.Fatal("expected a capability the requester lacks (SYS_ADMIN) to be rejected")
	}
}

func TestDecideNestedHostConfig_CapNormalizationVariants(t *testing.T) {
	// Docker may store CapAdd as "NET_RAW" or "CAP_NET_RAW"; the subset check
	// normalizes both sides, so a legitimate sibling is allowed regardless of
	// spelling on either side.
	cases := []struct {
		name        string
		requester   []string
		child       []string
		wantAllowed bool
	}{
		{"both bare", []string{"NET_RAW"}, []string{"NET_RAW"}, true},
		{"requester CAP_ prefixed", []string{"CAP_NET_RAW"}, []string{"NET_RAW"}, true},
		{"child CAP_ prefixed", []string{"NET_RAW"}, []string{"CAP_NET_RAW"}, true},
		{"lowercase child", []string{"NET_RAW"}, []string{"cap_net_raw"}, true},
		{"superset still blocked", []string{"NET_RAW"}, []string{"CAP_SYS_ADMIN"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hc := &unsafeHostConfig{CapAdd: tc.child}
			err := decideNestedHostConfig(hc, tc.requester, nil)
			if tc.wantAllowed && err != nil {
				t.Fatalf("expected allowed, got: %v", err)
			}
			if !tc.wantAllowed && err == nil {
				t.Fatal("expected rejected, got nil")
			}
		})
	}
}

func TestDecideNestedHostConfig_CapWithEmptyRequesterRejected(t *testing.T) {
	// Requester holds NO added capabilities (e.g. HostConfig.CapAdd nil) — any
	// requested cap is an escalation.
	hc := &unsafeHostConfig{CapAdd: []string{"NET_RAW"}}
	if err := decideNestedHostConfig(hc, nil, nil); err == nil {
		t.Fatal("expected any cap to be rejected when the requester holds none")
	}
}

// --- decideNestedHostConfig: SecurityOpt subset-of-requester ---

func TestDecideNestedHostConfig_SecurityOptSubsetAllowed(t *testing.T) {
	requesterOpts := []string{"no-new-privileges"}
	hc := &unsafeHostConfig{SecurityOpt: []string{"no-new-privileges"}}

	if err := decideNestedHostConfig(hc, nil, requesterOpts); err != nil {
		t.Fatalf("expected sibling security-opt ⊆ requester to be allowed, got: %v", err)
	}
}

func TestDecideNestedHostConfig_SecurityOptSupersetRejected(t *testing.T) {
	requesterOpts := []string{"no-new-privileges"}
	hc := &unsafeHostConfig{SecurityOpt: []string{"no-new-privileges", "seccomp=unconfined"}}

	if err := decideNestedHostConfig(hc, nil, requesterOpts); err == nil {
		t.Fatal("expected a security option the requester lacks (seccomp=unconfined) to be rejected")
	}
}

func TestDecideNestedHostConfig_SecurityOptCaseInsensitive(t *testing.T) {
	requesterOpts := []string{"No-New-Privileges"}
	hc := &unsafeHostConfig{SecurityOpt: []string{"no-new-privileges"}}

	if err := decideNestedHostConfig(hc, nil, requesterOpts); err != nil {
		t.Fatalf("expected case-insensitive security-opt match to be allowed, got: %v", err)
	}
}

// --- decideNestedHostConfig: the always-blocked fields (even under the flag) ---

func TestDecideNestedHostConfig_AlwaysBlockedEvenUnderFlag(t *testing.T) {
	// Even with a maximally-privileged requester, these fields are never a
	// legitimate subset and stay hard-blocked.
	requesterCaps := []string{"NET_RAW", "SYS_ADMIN"}
	requesterOpts := []string{"no-new-privileges", "seccomp=unconfined"}

	cases := []struct {
		name string
		hc   *unsafeHostConfig
	}{
		{"privileged", &unsafeHostConfig{Privileged: true}},
		{"host pid", &unsafeHostConfig{PidMode: "host"}},
		{"host network", &unsafeHostConfig{NetworkMode: "host"}},
		{"host ipc", &unsafeHostConfig{IpcMode: "host"}},
		{"host uts", &unsafeHostConfig{UTSMode: "host"}},
		{"host userns", &unsafeHostConfig{UsernsMode: "host"}},
		{"host cgroupns", &unsafeHostConfig{CgroupnsMode: "host"}},
		{"devices", &unsafeHostConfig{Devices: []any{map[string]any{"PathOnHost": "/dev/sda"}}}},
		{"device cgroup rules", &unsafeHostConfig{DeviceCgroupRules: []string{"c 1:1 rwm"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := decideNestedHostConfig(tc.hc, requesterCaps, requesterOpts); err == nil {
				t.Fatalf("expected %s to be blocked even under -allownestedbox", tc.name)
			}
		})
	}
}

func TestDecideNestedHostConfig_HardenedSiblingAllowed(t *testing.T) {
	// The exact shape cb produces for every box: --cap-add=NET_RAW +
	// --security-opt=no-new-privileges, requester identical. MUST be allowed.
	requesterCaps := []string{"NET_RAW"}
	requesterOpts := []string{"no-new-privileges"}
	hc := &unsafeHostConfig{
		CapAdd:      []string{"NET_RAW"},
		SecurityOpt: []string{"no-new-privileges"},
	}

	if err := decideNestedHostConfig(hc, requesterCaps, requesterOpts); err != nil {
		t.Fatalf("expected a cb-hardened sibling matching the requester to be allowed, got: %v", err)
	}
}

func TestDecideNestedHostConfig_NoUnsafeFieldsAllowed(t *testing.T) {
	if err := decideNestedHostConfig(&unsafeHostConfig{}, nil, nil); err != nil {
		t.Fatalf("expected an empty hostconfig to be allowed, got: %v", err)
	}
}

// --- decideUnsafeStrict: the default (-allownestedbox=false) path ---

func TestDecideUnsafeStrict_BlocksCapAddAndSecurityOpt(t *testing.T) {
	// The sacrosanct default: with the flag off, CapAdd and SecurityOpt are
	// unconditionally rejected (this is exactly what 403'd nested creation
	// before the relaxation). Byte-identical to upstream Claudebox.
	if err := decideUnsafeStrict(&unsafeHostConfig{CapAdd: []string{"NET_RAW"}}); err == nil {
		t.Fatal("strict path must reject any CapAdd")
	}
	if err := decideUnsafeStrict(&unsafeHostConfig{SecurityOpt: []string{"no-new-privileges"}}); err == nil {
		t.Fatal("strict path must reject any SecurityOpt")
	}
}

func TestDecideUnsafeStrict_AllowsEmpty(t *testing.T) {
	if err := decideUnsafeStrict(&unsafeHostConfig{}); err != nil {
		t.Fatalf("strict path must allow an empty hostconfig, got: %v", err)
	}
}

func TestDecideUnsafeStrict_CapAddMessage(t *testing.T) {
	// The exact upstream message — a regression guard on byte-identical default.
	err := decideUnsafeStrict(&unsafeHostConfig{CapAdd: []string{"NET_RAW"}})
	if err == nil || err.Error() != "adding capabilities is not allowed" {
		t.Fatalf("expected upstream message, got: %v", err)
	}
}

// --- helpers ---

func TestCapInSet(t *testing.T) {
	set := []string{"NET_RAW", "CAP_CHOWN"}
	cases := []struct {
		cap  string
		want bool
	}{
		{"NET_RAW", true},
		{"CAP_NET_RAW", true},
		{"net_raw", true},
		{"CHOWN", true},
		{"SYS_ADMIN", false},
		{"CAP_SYS_ADMIN", false},
	}
	for _, tc := range cases {
		if got := capInSet(tc.cap, set); got != tc.want {
			t.Errorf("capInSet(%q) = %v, want %v", tc.cap, got, tc.want)
		}
	}
}

func TestSecurityOptInSet(t *testing.T) {
	set := []string{"no-new-privileges", "label=disable"}
	cases := []struct {
		opt  string
		want bool
	}{
		{"no-new-privileges", true},
		{"No-New-Privileges", true},
		{" no-new-privileges ", true},
		{"label=disable", true},
		{"seccomp=unconfined", false},
	}
	for _, tc := range cases {
		if got := securityOptInSet(tc.opt, set); got != tc.want {
			t.Errorf("securityOptInSet(%q) = %v, want %v", tc.opt, got, tc.want)
		}
	}
}

// --- classifyContainerRequest: API-version prefix must be optional ---

func TestClassifyContainerRequest(t *testing.T) {
	cases := []struct {
		path                   string
		wantCreate, wantUpdate bool
	}{
		// Versioned (the historical happy path).
		{"/v1.45/containers/create", true, false},
		{"/v1.45/containers/abc123/update", false, true},
		// Unversioned — the daemon accepts these and the allowlist regex
		// permits them; the checks MUST classify them the same way (C2).
		{"/containers/create", true, false},
		{"/containers/abc123/update", false, true},
		// Odd but still valid version spellings.
		{"/v1.99/containers/create", true, false},
		// Non-matching paths.
		{"/v1.45/containers/json", false, false},
		{"/v1.45/containers/abc123/start", false, false},
		{"/v1.45/images/create", false, false},
		{"/containers/abc123/json", false, false},
		{"/_ping", false, false},
		{"", false, false},
	}
	for _, tc := range cases {
		gotCreate, gotUpdate := classifyContainerRequest(tc.path)
		if gotCreate != tc.wantCreate || gotUpdate != tc.wantUpdate {
			t.Errorf("classifyContainerRequest(%q) = (create=%v, update=%v), want (create=%v, update=%v)",
				tc.path, gotCreate, gotUpdate, tc.wantCreate, tc.wantUpdate)
		}
	}
}

// --- strSlice: mirror the daemon's string-or-array StrSlice decoding ---

func TestStrSliceUnmarshalJSON(t *testing.T) {
	cases := []struct {
		name string
		json string
		want []string
	}{
		{"array", `["NET_RAW","SYS_ADMIN"]`, []string{"NET_RAW", "SYS_ADMIN"}},
		{"bare string", `"SYS_ADMIN"`, []string{"SYS_ADMIN"}},
		{"null", `null`, nil},
		{"empty array", `[]`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var s strSlice
			if err := s.UnmarshalJSON([]byte(tc.json)); err != nil {
				t.Fatalf("UnmarshalJSON(%s) error: %v", tc.json, err)
			}
			if len(s) != len(tc.want) {
				t.Fatalf("UnmarshalJSON(%s) = %v, want %v", tc.json, []string(s), tc.want)
			}
			for i := range tc.want {
				if s[i] != tc.want[i] {
					t.Fatalf("UnmarshalJSON(%s) = %v, want %v", tc.json, []string(s), tc.want)
				}
			}
		})
	}
}

func newCreateReq(path, body string) *http.Request {
	return httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
}

// C2 regression: an UNVERSIONED create path must still hit the unsafe-field
// block. Before the fix, len(pathParts) >= 4 was false for "/containers/create"
// so checkUnsafeRestrictions returned nil (allow) and a Privileged container
// sailed through.
func TestCheckUnsafeRestrictions_UnversionedPathBlocksPrivileged(t *testing.T) {
	req := newCreateReq("/containers/create", `{"HostConfig":{"Privileged":true}}`)
	if err := checkUnsafeRestrictions(true, false, req); err == nil {
		t.Fatal("expected unversioned /containers/create with Privileged:true to be blocked")
	}
}

// C1 regression: CapAdd sent as a bare string (the daemon's StrSlice accepts it)
// must be decoded and blocked, not fail-open past the []string mismatch.
func TestCheckUnsafe_StringCapAddBlocked(t *testing.T) {
	req := newCreateReq("/v1.45/containers/create", `{"HostConfig":{"CapAdd":"SYS_ADMIN"}}`)
	if err := checkUnsafe(false, req); err == nil {
		t.Fatal("expected bare-string CapAdd:\"SYS_ADMIN\" to be blocked")
	}
}

// C1 regression: an unparseable create/update body must FAIL CLOSED (block),
// not forward unchecked.
func TestCheckUnsafe_FailClosedOnMalformedBody(t *testing.T) {
	req := newCreateReq("/v1.45/containers/create", `{"HostConfig":{`)
	if err := checkUnsafe(false, req); err == nil {
		t.Fatal("expected unparseable body to be blocked (fail closed)")
	}
}

// Guard against over-blocking: a well-formed create with no unsafe HostConfig
// fields must still be allowed. Fail-closed only rejects UNPARSEABLE bodies, not
// ordinary ones.
func TestCheckUnsafe_CleanRequestAllowed(t *testing.T) {
	req := newCreateReq("/v1.45/containers/create", `{"Image":"claudebox-agent:latest","HostConfig":{}}`)
	if err := checkUnsafe(false, req); err != nil {
		t.Fatalf("expected a clean create request to be allowed, got: %v", err)
	}
}

// --- privileged exec block ---

func TestIsExecCreatePath(t *testing.T) {
	cases := map[string]bool{
		"/v1.45/containers/abc123/exec": true,
		"/containers/abc123/exec":       true, // unversioned
		"/v1.45/containers/create":      false,
		"/v1.45/containers/abc/json":    false,
		"/v1.45/exec/abc/start":         false,
		"/v1.45/containers/abc/update":  false,
	}
	for path, want := range cases {
		if got := isExecCreatePath(path); got != want {
			t.Errorf("isExecCreatePath(%q) = %v, want %v", path, got, want)
		}
	}
}

// Escalation regression: `docker exec --privileged` on a --cap-drop=ALL box
// regains the full capability set (verified: CapEff 0x2000 → 0x1ffffffffff).
// The exec-create body carries a top-level Privileged flag that the unsafe
// check must reject.
func TestCheckUnsafeRestrictions_PrivilegedExecBlocked(t *testing.T) {
	req := newCreateReq("/v1.45/containers/abc123/exec", `{"Privileged":true,"Cmd":["sh"]}`)
	if err := checkUnsafeRestrictions(true, false, req); err == nil {
		t.Fatal("expected privileged exec to be blocked")
	}
	// Also via the unversioned path.
	req2 := newCreateReq("/containers/abc123/exec", `{"Privileged":true}`)
	if err := checkUnsafeRestrictions(true, false, req2); err == nil {
		t.Fatal("expected privileged exec (unversioned path) to be blocked")
	}
	// And even under -allownestedbox (privileged exec is never hardening).
	req3 := newCreateReq("/v1.45/containers/abc123/exec", `{"Privileged":true}`)
	if err := checkUnsafeRestrictions(true, true, req3); err == nil {
		t.Fatal("expected privileged exec to be blocked even under -allownestedbox")
	}
}

func TestCheckUnsafeRestrictions_NonPrivilegedExecAllowed(t *testing.T) {
	req := newCreateReq("/v1.45/containers/abc123/exec", `{"Cmd":["ls","-la"],"User":"agent"}`)
	if err := checkUnsafeRestrictions(true, false, req); err != nil {
		t.Fatalf("expected a normal (non-privileged) exec to be allowed, got: %v", err)
	}
}

func TestCheckExecUnsafe_FailClosedOnMalformedBody(t *testing.T) {
	req := newCreateReq("/v1.45/containers/abc123/exec", `{"Privileged":`)
	if err := checkExecUnsafe(req); err == nil {
		t.Fatal("expected unparseable exec body to be blocked (fail closed)")
	}
}
