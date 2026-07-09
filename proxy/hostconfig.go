package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// blockUnsafe is set via -blockunsafe flag or SP_BLOCKUNSAFE env var.
// Registered in init() so it participates in the upstream flag.Parse() call.
var blockUnsafe bool

func init() {
	defaultVal := false
	if val, ok := os.LookupEnv("SP_BLOCKUNSAFE"); ok {
		if parsedVal, err := strconv.ParseBool(val); err == nil {
			defaultVal = parsedVal
		}
	}
	flag.BoolVar(&blockUnsafe, "blockunsafe", defaultVal, "block containers with unsafe HostConfig fields")
}

// strSlice mirrors the Docker daemon's strslice.StrSlice: certain HostConfig
// fields (notably CapAdd/CapDrop) are modeled by the daemon as a type whose
// UnmarshalJSON accepts EITHER a JSON array of strings OR a single bare string.
// The proxy MUST decode these fields exactly as the daemon does. If it modeled
// CapAdd as a plain []string, a request like {"CapAdd":"SYS_ADMIN"} would fail
// the proxy's struct unmarshal (type error) while the daemon happily accepts it
// as ["SYS_ADMIN"] — a type-confusion bypass of the capability block.
type strSlice []string

func (s *strSlice) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		*s = nil
		return nil
	}
	if data[0] == '[' {
		var arr []string
		if err := json.Unmarshal(data, &arr); err != nil {
			return err
		}
		*s = arr
		return nil
	}
	var str string
	if err := json.Unmarshal(data, &str); err != nil {
		return err
	}
	*s = []string{str}
	return nil
}

// classifyContainerRequest reports whether the request path targets the Docker
// container "create" or "update" endpoint, treating the /vX.Y/ API-version
// prefix as OPTIONAL. The daemon serves unversioned paths (e.g.
// "/containers/create") and the proxy's allowlist regex permits them, so every
// security check must recognize them too. Anchoring on a fixed, version-prefixed
// path index (which requires len(parts) >= 4) silently skips the checks for an
// unversioned request — a full bypass. Locating the "containers" segment makes
// the classification independent of whether the prefix is present.
func classifyContainerRequest(path string) (isCreate, isUpdate bool) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if p != "containers" {
			continue
		}
		rest := parts[i+1:]
		switch {
		case len(rest) == 1 && rest[0] == "create":
			return true, false
		case len(rest) == 2 && rest[1] == "update":
			return false, true
		}
		return false, false
	}
	return false, false
}

// unsafeCreateRequest is a minimal subset for checking dangerous HostConfig fields.
type unsafeCreateRequest struct {
	HostConfig *unsafeHostConfig `json:"HostConfig,omitempty"`
}

type unsafeHostConfig struct {
	Privileged        bool     `json:"Privileged,omitempty"`
	CapAdd            strSlice `json:"CapAdd,omitempty"`
	PidMode           string   `json:"PidMode,omitempty"`
	NetworkMode       string   `json:"NetworkMode,omitempty"`
	IpcMode           string   `json:"IpcMode,omitempty"`
	UTSMode           string   `json:"UTSMode,omitempty"`
	UsernsMode        string   `json:"UsernsMode,omitempty"`
	CgroupnsMode      string   `json:"CgroupnsMode,omitempty"`
	SecurityOpt       []string `json:"SecurityOpt,omitempty"`
	Devices           []any    `json:"Devices,omitempty"`
	DeviceCgroupRules []string `json:"DeviceCgroupRules,omitempty"`
}

// checkUnsafeRestrictions blocks requests that attempt to create or update
// a container with dangerous HostConfig fields.
//
// allowNested threads the -allownestedbox opt-in through, exactly like
// checkBindMounts: when it is FALSE the behavior is byte-identical to the
// original unconditional strict block (decideUnsafeStrict) — the default path
// is sacrosanct. When TRUE, the CapAdd/SecurityOpt block is relaxed to a
// requester-subset check (decideNestedHostConfig); everything else stays hard
// blocked.
func checkUnsafeRestrictions(block bool, allowNested bool, r *http.Request) error {
	if !block {
		return nil
	}

	if r.Method != http.MethodPost {
		return nil
	}

	// Match container create/update with the API-version prefix optional, so an
	// unversioned "/containers/create" cannot slip past the unsafe-field block.
	isCreate, isUpdate := classifyContainerRequest(r.URL.Path)
	if isCreate || isUpdate {
		return checkUnsafe(allowNested, r)
	}
	// Exec create: POST /containers/{id}/exec carries a top-level Privileged
	// flag. `docker exec --privileged` on a --cap-drop=ALL box escalates the
	// exec process to the FULL capability set (verified: CapEff 0x2000 →
	// 0x1ffffffffff), defeating the container hardening — so it must be blocked
	// too. This is never legitimate hardening, so it is blocked regardless of
	// -allownestedbox.
	if isExecCreatePath(r.URL.Path) {
		return checkExecUnsafe(r)
	}
	return nil
}

// execCreateRequest is the minimal subset of a POST /containers/{id}/exec body
// needed to reject a privileged exec. Unlike container create, the exec body
// places Privileged at the TOP LEVEL (not under HostConfig).
type execCreateRequest struct {
	Privileged bool `json:"Privileged,omitempty"`
}

// isExecCreatePath reports whether the path is a container exec-create endpoint
// (POST /containers/{id}/exec), with the API-version prefix optional.
func isExecCreatePath(path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if p != "containers" {
			continue
		}
		rest := parts[i+1:]
		return len(rest) == 2 && rest[1] == "exec"
	}
	return false
}

// checkExecUnsafe blocks a privileged exec. Fails CLOSED on an unparseable body.
func checkExecUnsafe(r *http.Request) error {
	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}
	var req execCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		slog.Warn("blocking unparseable exec create body for unsafe check", "error", err)
		return fmt.Errorf("unparseable exec request body")
	}
	if req.Privileged {
		return fmt.Errorf("privileged exec is not allowed")
	}
	return nil
}

func checkUnsafe(allowNested bool, r *http.Request) error {
	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}

	var req unsafeCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		// Fail CLOSED: a create/update body the proxy cannot parse but the
		// daemon might still accept is exactly how an unsafe HostConfig gets
		// smuggled through. Reject rather than forward unchecked.
		slog.Warn("blocking unparseable container create/update body for unsafe check", "error", err)
		return fmt.Errorf("unparseable container request body")
	}

	hc := req.HostConfig
	if hc == nil {
		return nil
	}

	if !allowNested {
		// Default, strict path — kept byte-identical to the original,
		// unconditional enforcement. This is the invariant that must never
		// regress when -allownestedbox is not passed.
		return decideUnsafeStrict(hc)
	}

	// Opt-in relaxation: CapAdd/SecurityOpt are allowed iff a subset of the
	// requester's OWN; every other unsafe field stays unconditionally blocked.
	capAdd, securityOpt, err := lookupRequesterHostConfig(r.RemoteAddr)
	if err != nil {
		slog.Warn("unsafe hostconfig check: cannot determine requester", "error", err, "client", r.RemoteAddr)
		return fmt.Errorf("cannot determine requester hostconfig (%v)", err)
	}
	return decideNestedHostConfig(hc, capAdd, securityOpt)
}

// decideUnsafeStrict is the original, unconditional unsafe-field block. It is
// the -allownestedbox=false path and must stay byte-identical to the upstream
// Claudebox behavior (same checks, same order, same messages).
func decideUnsafeStrict(hc *unsafeHostConfig) error {
	if hc.Privileged {
		return fmt.Errorf("privileged mode is not allowed")
	}
	if len(hc.CapAdd) > 0 {
		return fmt.Errorf("adding capabilities is not allowed")
	}
	if hc.PidMode == "host" {
		return fmt.Errorf("host PID namespace is not allowed")
	}
	if hc.NetworkMode == "host" {
		return fmt.Errorf("host network mode is not allowed")
	}
	if hc.IpcMode == "host" {
		return fmt.Errorf("host IPC namespace is not allowed")
	}
	if hc.UTSMode == "host" {
		return fmt.Errorf("host UTS namespace is not allowed")
	}
	if hc.UsernsMode == "host" {
		return fmt.Errorf("host user namespace is not allowed")
	}
	if hc.CgroupnsMode == "host" {
		return fmt.Errorf("host cgroup namespace is not allowed")
	}
	if len(hc.SecurityOpt) > 0 {
		return fmt.Errorf("custom security options are not allowed")
	}
	if len(hc.Devices) > 0 {
		return fmt.Errorf("device mappings are not allowed")
	}
	if len(hc.DeviceCgroupRules) > 0 {
		return fmt.Errorf("device cgroup rules are not allowed")
	}

	return nil
}

// decideNestedHostConfig is the pure, side-effect-free core of the
// -allownestedbox HostConfig relaxation — no HTTP, no Docker socket — so it can
// be exercised directly by proxy/hostconfig_test.go. It mirrors the exact
// non-escalation philosophy of decideNestedBindMounts: a sibling can never
// exceed the requester.
//
// Rules:
//
//  1. Privileged, host PidMode/NetworkMode/IpcMode/UTSMode/UsernsMode/
//     CgroupnsMode, Devices, DeviceCgroupRules stay UNCONDITIONALLY blocked,
//     even under the flag. The requester (a cb-hardened box) never holds these,
//     and they are never "hardening" — so they can never be a subset of the
//     requester and are never legitimately needed by a sibling.
//  2. CapAdd is allowed iff EVERY requested capability is in the requester's
//     OWN CapAdd set (subset). cb hardens every box with --cap-drop=ALL
//     --cap-add=NET_RAW, so a legitimate sibling requests exactly NET_RAW,
//     which the requester holds; a sibling asking for SYS_ADMIN (which the
//     requester lacks) is rejected.
//  3. SecurityOpt is allowed iff EVERY requested option is in the requester's
//     OWN SecurityOpt set (subset). cb sets --security-opt=no-new-privileges on
//     every box, so a legitimate sibling carries exactly that.
//
// requesterCapAdd / requesterSecurityOpt are the requester's own values
// (from lookupRequesterHostConfig). This guarantees nested box creation can
// never grant a capability or security option the requester itself lacks.
func decideNestedHostConfig(hc *unsafeHostConfig, requesterCapAdd, requesterSecurityOpt []string) error {
	// Always-blocked fields (never a subset of the requester; never hardening).
	if hc.Privileged {
		return fmt.Errorf("privileged mode is not allowed")
	}
	if hc.PidMode == "host" {
		return fmt.Errorf("host PID namespace is not allowed")
	}
	if hc.NetworkMode == "host" {
		return fmt.Errorf("host network mode is not allowed")
	}
	if hc.IpcMode == "host" {
		return fmt.Errorf("host IPC namespace is not allowed")
	}
	if hc.UTSMode == "host" {
		return fmt.Errorf("host UTS namespace is not allowed")
	}
	if hc.UsernsMode == "host" {
		return fmt.Errorf("host user namespace is not allowed")
	}
	if hc.CgroupnsMode == "host" {
		return fmt.Errorf("host cgroup namespace is not allowed")
	}
	if len(hc.Devices) > 0 {
		return fmt.Errorf("device mappings are not allowed")
	}
	if len(hc.DeviceCgroupRules) > 0 {
		return fmt.Errorf("device cgroup rules are not allowed")
	}

	// CapAdd subset-of-requester.
	for _, cap := range hc.CapAdd {
		if !capInSet(cap, requesterCapAdd) {
			return fmt.Errorf("capability %q is not allowed — the requester does not hold it, so it cannot grant it to a sibling", cap)
		}
	}
	// SecurityOpt subset-of-requester.
	for _, opt := range hc.SecurityOpt {
		if !securityOptInSet(opt, requesterSecurityOpt) {
			return fmt.Errorf("security option %q is not allowed — the requester does not hold it, so it cannot grant it to a sibling", opt)
		}
	}

	return nil
}

// normalizeCap canonicalizes a Linux capability name for comparison: strip an
// optional CAP_ prefix and uppercase, so "NET_RAW", "net_raw" and "CAP_NET_RAW"
// all compare equal (Docker may store either spelling in HostConfig.CapAdd).
func normalizeCap(c string) string {
	c = strings.ToUpper(strings.TrimSpace(c))
	return strings.TrimPrefix(c, "CAP_")
}

// capInSet reports whether cap is present in set, comparing normalized names.
func capInSet(cap string, set []string) bool {
	target := normalizeCap(cap)
	for _, s := range set {
		if normalizeCap(s) == target {
			return true
		}
	}
	return false
}

// securityOptInSet reports whether opt is present in set. Security options are
// compared case-insensitively after trimming surrounding whitespace; both the
// request and the requester's stored value come from the identical cb code
// path, so exact (case-folded) matching is sufficient.
func securityOptInSet(opt string, set []string) bool {
	target := strings.TrimSpace(opt)
	for _, s := range set {
		if strings.EqualFold(strings.TrimSpace(s), target) {
			return true
		}
	}
	return false
}
