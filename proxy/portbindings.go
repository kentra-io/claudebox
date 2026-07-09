package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
)

// dropPublishPorts is set via -droppublishports flag or SP_DROPPUBLISHPORTS env var.
var dropPublishPorts bool

func init() {
	defaultVal := false
	if val, ok := os.LookupEnv("SP_DROPPUBLISHPORTS"); ok {
		if parsedVal, err := strconv.ParseBool(val); err == nil {
			defaultVal = parsedVal
		}
	}
	flag.BoolVar(&dropPublishPorts, "droppublishports", defaultVal, "strip HostConfig.PortBindings from container create/update requests")
}

// stripPortBindings removes HostConfig.PortBindings from container create and
// update requests. This prevents compose services from binding to host ports,
// eliminating port collisions when multiple agents run the same compose file.
//
// Unlike checkUnsafe (which rejects requests), this modifies the request body
// in-place and lets it proceed. Uses map[string]any to preserve all fields.
func stripPortBindings(drop bool, r *http.Request) error {
	if !drop {
		return nil
	}

	// Skip stripping if the requesting container opted in to port publishing
	if allowsPortPublish(r.RemoteAddr) {
		slog.Debug("skipping port binding strip — container has allow-port-publish label", "client", r.RemoteAddr)
		return nil
	}

	if r.Method != http.MethodPost {
		return nil
	}

	// API-version prefix optional, so an unversioned "/containers/create"
	// cannot slip past port-binding stripping.
	isCreate, isUpdate := classifyContainerRequest(r.URL.Path)
	if !isCreate && !isUpdate {
		return nil
	}

	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}

	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		// Fail CLOSED: a body the proxy cannot parse might carry host port
		// bindings it cannot strip. Reject rather than forward with ports
		// intact (the pipeline treats this error as blocking).
		slog.Warn("blocking unparseable container create/update body for port binding strip", "error", err)
		return fmt.Errorf("unparseable container request body")
	}

	// Check if HostConfig.PortBindings exists
	hcRaw, ok := parsed["HostConfig"]
	if !ok {
		return nil
	}
	hc, ok := hcRaw.(map[string]any)
	if !ok {
		return nil
	}
	pbRaw, ok := hc["PortBindings"]
	if !ok || pbRaw == nil {
		return nil
	}

	// Log what we're stripping
	if pb, ok := pbRaw.(map[string]any); ok && len(pb) > 0 {
		ports := make([]string, 0, len(pb))
		for p := range pb {
			ports = append(ports, p)
		}
		slog.Debug("stripping PortBindings from request", "ports", ports, "path", r.URL.Path)
	}

	// Remove PortBindings
	delete(hc, "PortBindings")
	parsed["HostConfig"] = hc

	// Re-marshal and replace request body
	newBody, err := json.Marshal(parsed)
	if err != nil {
		return err
	}

	r.Body = io.NopCloser(bytes.NewReader(newBody))
	r.ContentLength = int64(len(newBody))

	return nil
}

// allowsPortPublish checks whether the requesting container has the
// claudebox.allow-port-publish=true label, which opts it out of port binding
// stripping. Uses the same container lookup pattern as lookupProjectPath.
func allowsPortPublish(remoteAddr string) bool {
	clientIP, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		clientIP = remoteAddr
	}

	containers, err := listContainers()
	if err != nil {
		slog.Debug("allowsPortPublish: failed to list containers", "error", err)
		return false
	}

	for _, c := range containers {
		if c.NetworkSettings == nil {
			continue
		}
		for _, n := range c.NetworkSettings.Networks {
			if n.IPAddress == clientIP {
				return c.Labels["claudebox.allow-port-publish"] == "true"
			}
		}
	}

	return false
}
