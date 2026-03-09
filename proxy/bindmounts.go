package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"strings"
)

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
}

type containerNetworkSettings struct {
	Networks map[string]containerNetwork `json:"Networks"`
}

type containerNetwork struct {
	IPAddress string `json:"IPAddress"`
}

// checkBindMounts validates bind mount sources against the requesting
// container's claudebox.project-path label. It also rejects any attempt to
// set claudebox.* labels on child containers.
//
// This replaces the upstream checkBindMountRestrictions with per-container
// project-path-aware enforcement.
func checkBindMounts(r *http.Request) error {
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

	// Reject any claudebox.* labels — agents must not forge these
	for key := range req.Labels {
		if strings.HasPrefix(strings.ToLower(key), "claudebox.") {
			return fmt.Errorf("setting claudebox.* labels is not allowed")
		}
	}

	// Collect all bind mount source paths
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
	clientIP, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		// remoteAddr might not have a port
		clientIP = remoteAddr
	}

	containers, err := listContainers()
	if err != nil {
		return "", fmt.Errorf("failed to list containers: %w", err)
	}

	for _, c := range containers {
		if c.NetworkSettings == nil {
			continue
		}
		for _, net := range c.NetworkSettings.Networks {
			if net.IPAddress == clientIP {
				projectPath, ok := c.Labels["claudebox.project-path"]
				if !ok || projectPath == "" {
					return "", fmt.Errorf("container %s has no claudebox.project-path label", c.ID[:12])
				}
				return projectPath, nil
			}
		}
	}

	return "", fmt.Errorf("no container found with IP %s", clientIP)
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
