package main

import (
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

// unsafeCreateRequest is a minimal subset for checking dangerous HostConfig fields.
type unsafeCreateRequest struct {
	HostConfig *unsafeHostConfig `json:"HostConfig,omitempty"`
}

type unsafeHostConfig struct {
	Privileged        bool     `json:"Privileged,omitempty"`
	CapAdd            []string `json:"CapAdd,omitempty"`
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
func checkUnsafeRestrictions(block bool, r *http.Request) error {
	if !block {
		return nil
	}

	if r.Method != http.MethodPost {
		return nil
	}

	pathParts := strings.Split(r.URL.Path, "/")
	switch {
	case len(pathParts) >= 4 && pathParts[2] == "containers" && pathParts[3] == "create":
		// Container creation: /vX.xx/containers/create
		return checkUnsafe(r)
	case len(pathParts) >= 5 && pathParts[2] == "containers" && pathParts[4] == "update":
		// Container update: /vX.xx/containers/{id}/update
		return checkUnsafe(r)
	default:
		return nil
	}
}

func checkUnsafe(r *http.Request) error {
	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}

	var req unsafeCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		slog.Debug("failed to parse container request for unsafe check", "error", err)
		return nil // Don't block if we can't parse.
	}

	hc := req.HostConfig
	if hc == nil {
		return nil
	}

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
