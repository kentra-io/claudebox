package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// allowNestedBox is set via -allownestedbox flag or SP_ALLOWNESTEDBOX env
// var. Default false — leaves checkBindMounts's original strict behavior
// byte-identical. See decideNestedBindMounts's doc comment for the exact
// non-escalating relaxation this enables.
var allowNestedBox bool

func init() {
	defaultVal := false
	if val, ok := os.LookupEnv("SP_ALLOWNESTEDBOX"); ok {
		if parsedVal, err := strconv.ParseBool(val); err == nil {
			defaultVal = parsedVal
		}
	}
	flag.BoolVar(&allowNestedBox, "allownestedbox", defaultVal,
		"allow an already-running managed container to create sibling containers "+
			"(claudebox.* labels + bind mounts), non-escalating: it can never claim a "+
			"different project's identity, grant a sibling the port-publish privilege "+
			"the requester lacks, or reach a host path it doesn't already have")
}

// bindMountCreateRequest is the subset of a container create/update request
// needed to check bind mounts and labels.
type bindMountCreateRequest struct {
	HostConfig *bindMountHostConfig `json:"HostConfig,omitempty"`
	Mounts     []bindMountSpec      `json:"Mounts,omitempty"`
	Labels     map[string]string    `json:"Labels,omitempty"`
}

type bindMountHostConfig struct {
	Binds []string `json:"Binds,omitempty"`
	// Mounts is where the daemon actually places structured mounts from
	// `docker run --mount type=bind,source=...` (verified against the daemon:
	// such a request has HostConfig.Mounts set and HostConfig.Binds null). The
	// top-level Mounts field below is NOT populated by a real create request, so
	// without this field a `--mount` bind source escapes the project-path check.
	Mounts []bindMountSpec `json:"Mounts,omitempty"`
	// VolumesFrom inherits ALL mounts (including host binds) of another
	// container — e.g. `--volumes-from claudebox-socket-proxy` hands the box the
	// proxy's own Docker-socket bind, giving unproxied daemon access. Modeled so
	// it can be rejected.
	VolumesFrom []string `json:"VolumesFrom,omitempty"`
}

type bindMountSpec struct {
	Type   string `json:"Type,omitempty"`
	Source string `json:"Source,omitempty"`
	// VolumeOptions.DriverConfig lets a create request define a bind-backed
	// local volume INLINE (Type:"volume"), which collectBindSources skips as a
	// named volume — the same host escape as a standalone bind-backed volume,
	// but never touching /volumes/create. Modeled so it can be rejected.
	VolumeOptions *bindVolumeOptions `json:"VolumeOptions,omitempty"`
}

type bindVolumeOptions struct {
	DriverConfig *bindVolumeDriverConfig `json:"DriverConfig,omitempty"`
}

type bindVolumeDriverConfig struct {
	Name    string            `json:"Name,omitempty"`
	Options map[string]string `json:"Options,omitempty"`
}

// volumeCreateRequest is the subset of a POST /volumes/create body needed to
// reject host-bind-backed "named" volumes.
type volumeCreateRequest struct {
	Driver     string            `json:"Driver,omitempty"`
	DriverOpts map[string]string `json:"DriverOpts,omitempty"`
}

// isVolumeCreatePath reports whether the path is the volume-create endpoint
// (POST /volumes/create), with the API-version prefix optional.
func isVolumeCreatePath(path string) bool {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for i, p := range parts {
		if p == "volumes" {
			rest := parts[i+1:]
			return len(rest) == 1 && rest[0] == "create"
		}
	}
	return false
}

// checkVolumeCreate rejects creation of a local volume that bind-backs to a HOST
// path via driver options (`type=none,o=bind,device=/host/path`, or NFS-style
// `device=`). Such a volume is mounted by NAME (`-v vol:/dst`), so its Binds
// source has no leading '/' and collectBindSources skips it as a "named volume"
// — completely bypassing the bind-mount project-path enforcement. Verified
// against the daemon: a `device=/` local volume exposes the entire host root.
// Ordinary named volumes and tmpfs volumes set no `device`, so they are
// unaffected. Fails CLOSED on an unparseable body.
func checkVolumeCreate(r *http.Request) error {
	if r.Method != http.MethodPost {
		return nil
	}
	if !isVolumeCreatePath(r.URL.Path) {
		return nil
	}

	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}

	var req volumeCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		slog.Warn("blocking unparseable volume create body", "error", err)
		return fmt.Errorf("unparseable volume create body")
	}

	if bad, ok := hostBindDriverOpt(req.DriverOpts); ok {
		return fmt.Errorf("volume driver_opts %q is not allowed — a host-bind-backed volume bypasses bind-mount enforcement", bad)
	}
	return nil
}

// hostBindDriverOpt reports whether a local-volume driver-options map bind-backs
// the volume to a HOST path — the recipe (`type=none,o=bind,device=/path`, or an
// NFS-style `device=`) that turns a "named"/anonymous volume into an arbitrary
// host mount reachable by volume NAME (so it skips collectBindSources). Returns
// the offending option for the error message. Shared by the standalone
// /volumes/create path and the inline container-create path.
func hostBindDriverOpt(opts map[string]string) (offending string, isBind bool) {
	for k, v := range opts {
		key := strings.ToLower(strings.TrimSpace(k))
		val := strings.ToLower(strings.TrimSpace(v))
		// `device` is the host-path pointer — the necessary component.
		if key == "device" {
			return "device", true
		}
		// Defense in depth: the bind indicators too.
		if key == "o" && strings.Contains(val, "bind") {
			return "o=bind", true
		}
		if key == "type" && val == "none" {
			return "type=none", true
		}
	}
	return "", false
}

// rejectDangerousMounts blocks two host-escape vectors in a container
// create/update body that are NOT plain bind sources (so collectBindSources
// misses them), regardless of -allownestedbox:
//
//  1. An INLINE bind-backed volume: a Type:"volume" mount whose
//     VolumeOptions.DriverConfig.Options bind-backs to a host path. This is the
//     same escape as a standalone bind-backed /volumes/create, but defined
//     inline in the container-create request so checkVolumeCreate never sees it
//     (verified against the daemon: device=/ exposes host root).
//  2. HostConfig.VolumesFrom: inherits another container's mounts, e.g. the
//     socket-proxy's own /var/run/docker.sock bind → unproxied daemon access
//     (verified against the live proxy). Never a legitimate need for an agent
//     box, so any non-empty VolumesFrom is rejected.
func rejectDangerousMounts(req bindMountCreateRequest) error {
	if req.HostConfig != nil && len(req.HostConfig.VolumesFrom) > 0 {
		return fmt.Errorf("HostConfig.VolumesFrom is not allowed — it can inherit host mounts (e.g. the proxy's Docker socket)")
	}

	checkSpecs := func(specs []bindMountSpec) error {
		for _, m := range specs {
			if m.VolumeOptions == nil || m.VolumeOptions.DriverConfig == nil {
				continue
			}
			if bad, ok := hostBindDriverOpt(m.VolumeOptions.DriverConfig.Options); ok {
				return fmt.Errorf("inline volume driver option %q is not allowed — a host-bind-backed volume bypasses bind-mount enforcement", bad)
			}
		}
		return nil
	}
	if req.HostConfig != nil {
		if err := checkSpecs(req.HostConfig.Mounts); err != nil {
			return err
		}
	}
	return checkSpecs(req.Mounts)
}

// containerListEntry matches the relevant fields from GET /containers/json.
type containerListEntry struct {
	ID              string                    `json:"Id"`
	Labels          map[string]string         `json:"Labels"`
	NetworkSettings *containerNetworkSettings `json:"NetworkSettings"`
	Mounts          []containerMountEntry     `json:"Mounts"`
}

type containerNetworkSettings struct {
	Networks map[string]containerNetwork `json:"Networks"`
}

type containerNetwork struct {
	IPAddress string `json:"IPAddress"`
}

// containerMountEntry matches one entry of the "Mounts" array Docker returns
// per container in GET /containers/json — used to discover the requester's
// OWN existing bind-mount sources for the nested-box-creation relaxation.
type containerMountEntry struct {
	Type   string `json:"Type"`
	Source string `json:"Source"`
}

// checkBindMounts validates bind mount sources against the requesting
// container's claudebox.project-path label. It also rejects any attempt to
// set claudebox.* labels on child containers — UNLESS allowNested is true,
// in which case the opt-in, non-escalating relaxation implemented by
// decideNestedBindMounts applies instead.
//
// This replaces the upstream checkBindMountRestrictions with per-container
// project-path-aware enforcement.
func checkBindMounts(allowNested bool, r *http.Request) error {
	if r.Method != http.MethodPost {
		return nil
	}

	// Only check container create and update requests (API-version prefix
	// optional, so an unversioned "/containers/create" cannot slip past the
	// bind-mount enforcement).
	isCreate, isUpdate := classifyContainerRequest(r.URL.Path)
	if !isCreate && !isUpdate {
		return nil
	}

	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}

	var req bindMountCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		// Fail CLOSED: an unparseable create/update body could carry bind
		// mounts or claudebox.* labels the proxy cannot see. Reject rather
		// than forward unchecked.
		slog.Warn("blocking unparseable container create/update body for bind mount check", "error", err)
		return fmt.Errorf("unparseable container request body")
	}

	// Reject inline bind-backed volumes and VolumesFrom before the strict/nested
	// split — neither is ever legitimate, and both bypass collectBindSources.
	if err := rejectDangerousMounts(req); err != nil {
		return err
	}

	bindSources := collectBindSources(req)

	if !allowNested {
		// Default, strict path — kept byte-identical to the original,
		// unconditional enforcement (this is the invariant that must never
		// regress when -allownestedbox is not passed).

		// Reject any claudebox.* labels — agents must not forge these
		for key := range req.Labels {
			if strings.HasPrefix(strings.ToLower(key), "claudebox.") {
				return fmt.Errorf("setting claudebox.* labels is not allowed")
			}
		}

		// No bind mounts → allow
		if len(bindSources) == 0 {
			return nil
		}

		// Look up the requesting container's project path by its IP
		projectPath, err := lookupProjectPath(r.RemoteAddr)
		if err != nil {
			slog.Warn("bind mount check: cannot determine project path", "error", err, "client", r.RemoteAddr)
			return fmt.Errorf("bind mounts not allowed (no project path configured)")
		}

		// Validate each bind mount source is within the project directory
		cleanProject := filepath.Clean(projectPath)
		for _, src := range bindSources {
			cleanSrc := filepath.Clean(src)
			if !isSubpath(cleanSrc, cleanProject) {
				return fmt.Errorf("bind mount source %s is outside project directory %s", src, projectPath)
			}
		}

		return nil
	}

	// Opt-in, non-escalating relaxation (see decideNestedBindMounts).
	if len(req.Labels) == 0 && len(bindSources) == 0 {
		return nil
	}

	projectPath, mounts, requesterLabels, err := lookupRequesterInfo(r.RemoteAddr)
	if err != nil {
		slog.Warn("bind mount check: cannot determine requester info", "error", err, "client", r.RemoteAddr)
		return fmt.Errorf("bind mounts not allowed (no project path configured)")
	}

	return decideNestedBindMounts(projectPath, mounts, requesterLabels, req.Labels, bindSources)
}

// collectBindSources extracts every bind-mount source path from a container
// create/update request, from both the legacy HostConfig.Binds strings and
// the structured top-level Mounts array.
func collectBindSources(req bindMountCreateRequest) []string {
	var bindSources []string

	// From HostConfig.Binds: "host_path:container_path[:options]"
	if req.HostConfig != nil {
		for _, bind := range req.HostConfig.Binds {
			parts := strings.SplitN(bind, ":", 3)
			src := parts[0]
			// Named volumes don't start with / or .
			if strings.HasPrefix(src, "/") || strings.HasPrefix(src, ".") {
				bindSources = append(bindSources, src)
			}
		}
		// From HostConfig.Mounts — where `docker run --mount type=bind` actually
		// puts its source (the real create-request location; see the struct doc).
		for _, m := range req.HostConfig.Mounts {
			if strings.EqualFold(m.Type, "bind") && m.Source != "" {
				bindSources = append(bindSources, m.Source)
			}
		}
	}

	// From top-level Mounts (defensive: not populated by a real create request,
	// but kept so any client that sends it here is still enforced).
	for _, m := range req.Mounts {
		if strings.EqualFold(m.Type, "bind") && m.Source != "" {
			bindSources = append(bindSources, m.Source)
		}
	}

	return bindSources
}

// decideNestedBindMounts is the pure, side-effect-free core of the
// -allownestedbox relaxation — no HTTP, no Docker socket — so it can be
// exercised directly by proxy/bindmounts_test.go.
//
// Rules (all must hold; this is what makes the relaxation NON-ESCALATING —
// the general principle is that a sibling may not gain any host access or
// privilege the requester itself lacks):
//
//  1. claudebox.project-path, if present, must equal the requester's own
//     project path OR be a subpath under it. This covers the real use case:
//     a change-box runs in a git worktree under the project (e.g.
//     "<project>/.worktrees/<branch>"), so its project-path is a subpath of
//     the requester's, never an exact match. A sibling can declare itself
//     part of the requester's project (at or under its own path), but it can
//     never forge a DIFFERENT, unrelated project's identity — nor a mere
//     sibling directory that happens to share a path prefix (isSubpath
//     enforces a path-separator boundary, so e.g. a project at
//     "/…/harness-evil" is not treated as under "/…/harness") — to escape
//     that project's boundary by proxy.
//  2. claudebox.allow-port-publish: if the request sets it truthy, the
//     requester's OWN container must already carry
//     claudebox.allow-port-publish=true. This label is a real HOST privilege
//     — it exempts the container from -droppublishports (see
//     allowsPortPublish in portbindings.go), letting it bind host ports. A
//     requester without that privilege must not be able to mint a sibling
//     that has it.
//  3. Every bind mount source must be either (a) within the requester's own
//     project directory (today's rule, unchanged), or (b) a subpath of one
//     of the requester's OWN existing mount sources. (b) guarantees a
//     sibling is only ever handed a host path the requester already has —
//     no NEW host path is ever exposed by this relaxation.
//
// NOTE on the remaining claudebox.* labels (claudebox.worktree,
// claudebox.compose-prefix, claudebox.managed): these are deliberately NOT
// pinned to the requester's values. A legitimate sibling for a different
// worktree of the SAME project has a different worktree label and thus a
// different deterministic compose-prefix, so requiring them to match would
// break legitimate sibling creation. They remain forgeable, but ONLY within
// the same project (rule 1 pins project-path), so this is a within-project
// isolation nuance (e.g. worktree-visibility scoping) — not a host escape
// and not a cross-project break.
func decideNestedBindMounts(requesterProjectPath string, requesterMounts []string, requesterLabels, labels map[string]string, bindSources []string) error {
	cleanProject := filepath.Clean(requesterProjectPath)

	requesterHasPortPublish := requesterLabels["claudebox.allow-port-publish"] == "true"

	for key, val := range labels {
		if !strings.HasPrefix(strings.ToLower(key), "claudebox.") {
			continue
		}
		if strings.EqualFold(key, "claudebox.project-path") {
			cleanVal := filepath.Clean(val)
			if !isSubpath(cleanVal, cleanProject) {
				return fmt.Errorf("claudebox.project-path label %q is not the requester's own project path %q or a subpath under it — nested box creation cannot forge a different project", val, requesterProjectPath)
			}
		}
		if strings.EqualFold(key, "claudebox.allow-port-publish") && isTruthyLabel(val) && !requesterHasPortPublish {
			return fmt.Errorf("claudebox.allow-port-publish=%q is not allowed — the requester does not hold the port-publish privilege, so it cannot grant it to a sibling", val)
		}
	}

	if len(bindSources) == 0 {
		return nil
	}

	for _, src := range bindSources {
		cleanSrc := filepath.Clean(src)
		if isSubpath(cleanSrc, cleanProject) {
			continue
		}
		if isSubpathOfAnyMount(cleanSrc, requesterMounts) {
			continue
		}
		return fmt.Errorf("bind mount source %s is outside project directory %s and not among the requester's existing mounts", src, requesterProjectPath)
	}

	return nil
}

// isTruthyLabel reports whether a label value should be treated as "on" for
// privilege purposes. allowsPortPublish (portbindings.go) currently honors
// only the exact string "true", but we gate on a broader truthy set so the
// privilege check stays conservative if that comparison ever loosens — a
// requester that lacks the privilege can never mint a sibling that claims it
// in any spelling.
func isTruthyLabel(val string) bool {
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "yes", "on":
		return true
	default:
		return false
	}
}

// isSubpathOfAnyMount reports whether child is a subpath of (or equal to)
// any of the given mount source paths.
func isSubpathOfAnyMount(child string, mounts []string) bool {
	for _, m := range mounts {
		if isSubpath(child, filepath.Clean(m)) {
			return true
		}
	}
	return false
}

// isSubpath checks if child is equal to or under parent using path separator
// boundary checks to prevent prefix attacks (e.g., /workspace-evil matching /workspace).
func isSubpath(child, parent string) bool {
	if child == parent {
		return true
	}
	prefix := parent + string(filepath.Separator)
	return strings.HasPrefix(child, prefix)
}

// lookupProjectPath finds the claudebox.project-path label for the container
// whose IP matches the requesting client.
func lookupProjectPath(remoteAddr string) (string, error) {
	projectPath, _, _, err := lookupRequesterInfo(remoteAddr)
	return projectPath, err
}

// findRequesterContainer finds the running container whose network IP matches
// the requesting client, keyed by client IP the same way lookupProjectPath is.
// It is the shared IP-match used by both lookupRequesterInfo (bind-mount +
// label relaxation) and lookupRequesterHostConfig (the CapAdd/SecurityOpt
// subset relaxation) so the two never diverge on how "the requester" is
// identified.
func findRequesterContainer(remoteAddr string) (containerListEntry, error) {
	clientIP, _, splitErr := net.SplitHostPort(remoteAddr)
	if splitErr != nil {
		// remoteAddr might not have a port
		clientIP = remoteAddr
	}

	containers, err := listContainers()
	if err != nil {
		return containerListEntry{}, fmt.Errorf("failed to list containers: %w", err)
	}

	for _, c := range containers {
		if c.NetworkSettings == nil {
			continue
		}
		for _, net := range c.NetworkSettings.Networks {
			if net.IPAddress == clientIP {
				return c, nil
			}
		}
	}

	return containerListEntry{}, fmt.Errorf("no container found with IP %s", clientIP)
}

// lookupRequesterInfo finds the requesting container's claudebox.project-path
// label, the source paths of its own bind mounts, AND its own label set,
// matching by client IP the same way lookupProjectPath does. The mount
// sources and labels are what the -allownestedbox relaxation uses to prove a
// sibling is only ever handed access/privileges the requester already holds —
// no new host path and no new host-port-publish privilege are ever exposed.
func lookupRequesterInfo(remoteAddr string) (projectPath string, mountSources []string, labels map[string]string, err error) {
	c, err := findRequesterContainer(remoteAddr)
	if err != nil {
		return "", nil, nil, err
	}
	pp, ok := c.Labels["claudebox.project-path"]
	if !ok || pp == "" {
		return "", nil, nil, fmt.Errorf("container %s has no claudebox.project-path label", c.ID[:12])
	}
	var sources []string
	for _, m := range c.Mounts {
		if strings.EqualFold(m.Type, "bind") && m.Source != "" {
			sources = append(sources, m.Source)
		}
	}
	return pp, sources, c.Labels, nil
}

// inspectHostConfig captures the CapAdd/SecurityOpt of a container from a full
// GET /containers/<id>/json inspect — these are NOT present on the
// GET /containers/json list entries (which carry only a HostConfig summary),
// so the CapAdd/SecurityOpt subset relaxation needs a per-container inspect.
type inspectHostConfig struct {
	CapAdd      []string `json:"CapAdd"`
	SecurityOpt []string `json:"SecurityOpt"`
}

type containerInspect struct {
	HostConfig *inspectHostConfig `json:"HostConfig"`
}

// inspectContainer fetches a single container's full inspect JSON directly over
// the Docker socket (not through the proxy), the same dial pattern as
// listContainers.
func inspectContainer(id string) (*containerInspect, error) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.Dial("unix", "/var/run/docker.sock")
			},
		},
	}

	resp, err := client.Get("http://localhost/v1.45/containers/" + id + "/json")
	if err != nil {
		return nil, fmt.Errorf("docker inspect request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read docker inspect response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker inspect returned %d: %s", resp.StatusCode, string(body))
	}

	var ci containerInspect
	if err := json.Unmarshal(body, &ci); err != nil {
		return nil, fmt.Errorf("failed to parse container inspect: %w", err)
	}
	return &ci, nil
}

// lookupRequesterHostConfig returns the requesting container's OWN
// HostConfig.CapAdd and HostConfig.SecurityOpt, matching by client IP. These
// are what the -allownestedbox CapAdd/SecurityOpt relaxation checks a sibling
// request against: a sibling may only ever carry capabilities / security
// options the requester itself already holds (subset), so nested box creation
// can never escalate beyond the requester.
func lookupRequesterHostConfig(remoteAddr string) (capAdd []string, securityOpt []string, err error) {
	c, err := findRequesterContainer(remoteAddr)
	if err != nil {
		return nil, nil, err
	}
	ci, err := inspectContainer(c.ID)
	if err != nil {
		return nil, nil, err
	}
	if ci.HostConfig == nil {
		return nil, nil, nil
	}
	return ci.HostConfig.CapAdd, ci.HostConfig.SecurityOpt, nil
}

// listContainers queries the Docker daemon over the Unix socket to get all
// running containers with their labels and network settings.
func listContainers() ([]containerListEntry, error) {
	// Connect to the Docker socket directly (not through the proxy itself)
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.Dial("unix", "/var/run/docker.sock")
			},
		},
	}

	resp, err := client.Get("http://localhost/v1.45/containers/json")
	if err != nil {
		return nil, fmt.Errorf("docker API request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read docker API response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker API returned %d: %s", resp.StatusCode, string(body))
	}

	var containers []containerListEntry
	if err := json.Unmarshal(body, &containers); err != nil {
		return nil, fmt.Errorf("failed to parse container list: %w", err)
	}

	return containers, nil
}
