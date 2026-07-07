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
			"different project's identity or reach a host path it doesn't already have")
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
}

type bindMountSpec struct {
	Type   string `json:"Type,omitempty"`
	Source string `json:"Source,omitempty"`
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

	// Only check container create and update requests
	pathParts := strings.Split(r.URL.Path, "/")
	isCreate := len(pathParts) >= 4 && pathParts[len(pathParts)-2] == "containers" && pathParts[len(pathParts)-1] == "create"
	isUpdate := len(pathParts) >= 5 && pathParts[len(pathParts)-3] == "containers" && pathParts[len(pathParts)-1] == "update"

	if !isCreate && !isUpdate {
		return nil
	}

	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}

	var req bindMountCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		slog.Debug("failed to parse container request for bind mount check", "error", err)
		return nil // Don't block if we can't parse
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

	projectPath, mounts, err := lookupRequesterInfo(r.RemoteAddr)
	if err != nil {
		slog.Warn("bind mount check: cannot determine requester info", "error", err, "client", r.RemoteAddr)
		return fmt.Errorf("bind mounts not allowed (no project path configured)")
	}

	return decideNestedBindMounts(projectPath, mounts, req.Labels, bindSources)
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
	}

	// From top-level Mounts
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
// Rules (both must hold; this is what makes the relaxation NON-ESCALATING):
//
//  1. claudebox.* labels are allowed through, EXCEPT claudebox.project-path:
//     if present, it must equal the requester's own project path. A sibling
//     can declare itself part of the requester's project, but it can never
//     forge a DIFFERENT project's identity to escape that project's
//     boundary by proxy.
//  2. Every bind mount source must be either (a) within the requester's own
//     project directory (today's rule, unchanged), or (b) a subpath of one
//     of the requester's OWN existing mount sources. (b) guarantees a
//     sibling is only ever handed a host path the requester already has —
//     no NEW host path is ever exposed by this relaxation.
func decideNestedBindMounts(requesterProjectPath string, requesterMounts []string, labels map[string]string, bindSources []string) error {
	cleanProject := filepath.Clean(requesterProjectPath)

	for key, val := range labels {
		if !strings.HasPrefix(strings.ToLower(key), "claudebox.") {
			continue
		}
		if strings.EqualFold(key, "claudebox.project-path") && filepath.Clean(val) != cleanProject {
			return fmt.Errorf("claudebox.project-path label %q does not match requester's own project path %q — nested box creation cannot forge a different project", val, requesterProjectPath)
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
	projectPath, _, err := lookupRequesterInfo(remoteAddr)
	return projectPath, err
}

// lookupRequesterInfo finds the requesting container's claudebox.project-path
// label AND the source paths of its own bind mounts, matching by client IP
// the same way lookupProjectPath does. The mount sources are what the
// -allownestedbox relaxation uses to prove a sibling is only ever handed
// access the requester already holds — no new host path is ever exposed.
func lookupRequesterInfo(remoteAddr string) (projectPath string, mountSources []string, err error) {
	clientIP, _, splitErr := net.SplitHostPort(remoteAddr)
	if splitErr != nil {
		// remoteAddr might not have a port
		clientIP = remoteAddr
	}

	containers, err := listContainers()
	if err != nil {
		return "", nil, fmt.Errorf("failed to list containers: %w", err)
	}

	for _, c := range containers {
		if c.NetworkSettings == nil {
			continue
		}
		for _, net := range c.NetworkSettings.Networks {
			if net.IPAddress != clientIP {
				continue
			}
			pp, ok := c.Labels["claudebox.project-path"]
			if !ok || pp == "" {
				return "", nil, fmt.Errorf("container %s has no claudebox.project-path label", c.ID[:12])
			}
			var sources []string
			for _, m := range c.Mounts {
				if strings.EqualFold(m.Type, "bind") && m.Source != "" {
					sources = append(sources, m.Source)
				}
			}
			return pp, sources, nil
		}
	}

	return "", nil, fmt.Errorf("no container found with IP %s", clientIP)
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
