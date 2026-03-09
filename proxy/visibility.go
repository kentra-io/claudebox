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
	"strconv"
	"strings"
)

// worktreeVisibility is set via -worktreevisibility flag or SP_WORKTREEVISIBILITY env var.
var worktreeVisibility bool

func init() {
	defaultVal := false
	if val, ok := os.LookupEnv("SP_WORKTREEVISIBILITY"); ok {
		if parsedVal, err := strconv.ParseBool(val); err == nil {
			defaultVal = parsedVal
		}
	}
	flag.BoolVar(&worktreeVisibility, "worktreevisibility", defaultVal,
		"filter container visibility by claudebox.worktree label so each worktree only sees its own containers")
}

// filterWorktreeVisibility enforces worktree-scoped container isolation.
//
// For GET /containers/json: queries Docker directly, filters out containers
// belonging to a different worktree, writes the filtered JSON response, and
// returns handled=true so the caller skips proxying.
//
// For container-targeted operations (inspect, exec, stop, rm) and
// /networks/{id}/connect: inspects the target container's worktree label and
// blocks with an error if there's a mismatch.
//
// Containers without a claudebox.worktree label are visible to all worktrees
// (system containers).
func filterWorktreeVisibility(enabled bool, w http.ResponseWriter, r *http.Request) (handled bool, err error) {
	if !enabled {
		return false, nil
	}

	// Determine the requesting container's worktree
	requesterWorktree := lookupWorktreeLabel(r.RemoteAddr)
	if requesterWorktree == "" {
		// Requester has no worktree label — no filtering needed
		return false, nil
	}

	pathParts := strings.Split(r.URL.Path, "/")

	// GET /containers/json — filter the container list response
	if r.Method == http.MethodGet {
		for i, p := range pathParts {
			if p == "containers" && i+1 < len(pathParts) && pathParts[i+1] == "json" {
				if err := writeFilteredContainerList(w, r, requesterWorktree); err != nil {
					slog.Error("worktree visibility: failed to filter container list", "error", err)
					return false, nil // Fall through to proxy on error
				}
				return true, nil
			}
		}
	}

	// Container-targeted operations: /containers/{id}/inspect, /exec, /stop, /kill, /rm, /start, /restart, /wait, /attach, /logs
	for i, p := range pathParts {
		if p == "containers" && i+1 < len(pathParts) {
			target := pathParts[i+1]
			// Skip collection-level endpoints
			if containerListActions[target] {
				break
			}
			// This is a container-targeted operation — check worktree
			if err := checkContainerWorktree(target, requesterWorktree); err != nil {
				return false, err
			}
			break
		}
	}

	// Network connect: POST /networks/{id}/connect — check the Container in the body
	if r.Method == http.MethodPost {
		for i, p := range pathParts {
			if p == "networks" && i+2 < len(pathParts) && pathParts[i+2] == "connect" {
				if err := checkNetworkConnectWorktree(r, requesterWorktree); err != nil {
					return false, err
				}
				break
			}
		}
	}

	return false, nil
}

// lookupWorktreeLabel finds the claudebox.worktree label for the container
// whose IP matches the requesting client.
func lookupWorktreeLabel(remoteAddr string) string {
	clientIP, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		clientIP = remoteAddr
	}

	containers, err := listContainers()
	if err != nil {
		slog.Debug("worktree visibility: failed to list containers", "error", err)
		return ""
	}

	for _, c := range containers {
		if c.NetworkSettings == nil {
			continue
		}
		for _, n := range c.NetworkSettings.Networks {
			if n.IPAddress == clientIP {
				return c.Labels["claudebox.worktree"]
			}
		}
	}

	return ""
}

// writeFilteredContainerList queries Docker for the container list, filters
// out containers belonging to a different worktree, and writes the JSON
// response directly to w.
func writeFilteredContainerList(w http.ResponseWriter, r *http.Request, requesterWorktree string) error {
	// Query Docker API directly, forwarding query parameters
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.Dial("unix", "/var/run/docker.sock")
			},
		},
	}

	dockerURL := "http://localhost/v1.45/containers/json"
	if r.URL.RawQuery != "" {
		dockerURL += "?" + r.URL.RawQuery
	}

	resp, err := client.Get(dockerURL)
	if err != nil {
		return fmt.Errorf("docker API request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read docker API response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		// Pass through non-200 responses as-is
		w.WriteHeader(resp.StatusCode)
		w.Write(body)
		return nil
	}

	// Parse the full container list (using json.RawMessage to preserve all fields)
	var rawContainers []json.RawMessage
	if err := json.Unmarshal(body, &rawContainers); err != nil {
		return fmt.Errorf("failed to parse container list: %w", err)
	}

	// Filter: keep containers that either have no worktree label or match the requester's
	var filtered []json.RawMessage
	for _, raw := range rawContainers {
		var entry struct {
			Labels map[string]string `json:"Labels"`
		}
		if err := json.Unmarshal(raw, &entry); err != nil {
			// Can't parse labels — keep the container (safe default)
			filtered = append(filtered, raw)
			continue
		}

		containerWorktree, hasLabel := entry.Labels["claudebox.worktree"]
		if !hasLabel || containerWorktree == "" || containerWorktree == requesterWorktree {
			filtered = append(filtered, raw)
		} else {
			slog.Debug("worktree visibility: hiding container from list",
				"containerWorktree", containerWorktree,
				"requesterWorktree", requesterWorktree)
		}
	}

	// Marshal filtered list
	result, err := json.Marshal(filtered)
	if err != nil {
		return fmt.Errorf("failed to marshal filtered container list: %w", err)
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(result)
	return nil
}

// checkContainerWorktree inspects a target container and verifies that its
// claudebox.worktree label matches the requester's. Containers without the
// label are allowed (system containers).
func checkContainerWorktree(containerRef string, requesterWorktree string) error {
	labels, err := inspectContainerLabels(containerRef)
	if err != nil {
		slog.Debug("worktree visibility: failed to inspect container", "container", containerRef, "error", err)
		return nil // Don't block if we can't inspect — let Docker handle unknown containers
	}

	containerWorktree, hasLabel := labels["claudebox.worktree"]
	if !hasLabel || containerWorktree == "" {
		return nil // System container — allow access
	}

	if containerWorktree != requesterWorktree {
		return fmt.Errorf("container %s belongs to worktree %q, access denied from worktree %q",
			containerRef, containerWorktree, requesterWorktree)
	}

	return nil
}

// checkNetworkConnectWorktree reads the Container field from a network connect
// request body and checks its worktree label.
func checkNetworkConnectWorktree(r *http.Request, requesterWorktree string) error {
	body, err := readAndRestoreBody(r)
	if err != nil {
		return nil // Can't read body, skip check
	}

	var parsed struct {
		Container string `json:"Container"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Container == "" {
		return nil
	}

	return checkContainerWorktree(parsed.Container, requesterWorktree)
}

// inspectContainerLabels calls the Docker API to inspect a container and
// returns its labels.
func inspectContainerLabels(containerRef string) (map[string]string, error) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(_ context.Context, _, _ string) (net.Conn, error) {
				return net.Dial("unix", "/var/run/docker.sock")
			},
		},
	}

	resp, err := client.Get(fmt.Sprintf("http://localhost/v1.45/containers/%s/json", containerRef))
	if err != nil {
		return nil, fmt.Errorf("docker inspect failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read inspect response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker inspect returned %d", resp.StatusCode)
	}

	var result struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, fmt.Errorf("failed to parse inspect response: %w", err)
	}

	return result.Config.Labels, nil
}
