package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// rewriteContainerNames is set via -rewritecontainernames flag or SP_REWRITECONTAINERNAMES env var.
var rewriteContainerNames bool

func init() {
	defaultVal := false
	if val, ok := os.LookupEnv("SP_REWRITECONTAINERNAMES"); ok {
		if parsedVal, err := strconv.ParseBool(val); err == nil {
			defaultVal = parsedVal
		}
	}
	flag.BoolVar(&rewriteContainerNames, "rewritecontainernames", defaultVal,
		"prefix container names with the requesting agent's compose project name to prevent collisions")
}

// --- Prefix cache ---

var (
	prefixCache    = make(map[string]string) // client IP → compose prefix
	prefixCacheMu  sync.RWMutex
	prefixCacheAt  time.Time
	prefixCacheTTL = 10 * time.Second
)

// lookupComposePrefix returns the claudebox.compose-prefix label for the
// container whose IP matches the requesting client. Results are cached.
func lookupComposePrefix(remoteAddr string) string {
	clientIP, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		clientIP = remoteAddr
	}

	// Check cache
	prefixCacheMu.RLock()
	if time.Since(prefixCacheAt) < prefixCacheTTL {
		prefix, ok := prefixCache[clientIP]
		prefixCacheMu.RUnlock()
		if ok {
			return prefix
		}
		return ""
	}
	prefixCacheMu.RUnlock()

	// Cache miss or expired — refresh from Docker daemon
	containers, err := listContainers()
	if err != nil {
		slog.Debug("container name rewrite: failed to list containers", "error", err)
		return ""
	}

	newCache := make(map[string]string)
	for _, c := range containers {
		if c.NetworkSettings == nil {
			continue
		}
		prefix := c.Labels["claudebox.compose-prefix"]
		if prefix == "" {
			continue
		}
		for _, n := range c.NetworkSettings.Networks {
			if n.IPAddress != "" {
				newCache[n.IPAddress] = prefix
			}
		}
	}

	prefixCacheMu.Lock()
	prefixCache = newCache
	prefixCacheAt = time.Now()
	prefixCacheMu.Unlock()

	return newCache[clientIP]
}

// --- Name rewriting logic ---

// hexIDPattern matches Docker container IDs (12 or 64 hex chars).
var hexIDPattern = regexp.MustCompile(`^[0-9a-f]{12,64}$`)

// containerListActions are path segments after "containers" that are NOT
// container names — they're collection-level endpoints.
var containerListActions = map[string]bool{
	"json":   true, // GET /containers/json (list)
	"create": true, // POST /containers/create
	"prune":  true, // POST /containers/prune
}

// shouldRewriteName returns true if the given name should be prefixed.
func shouldRewriteName(name, prefix string) bool {
	if name == "" {
		return false
	}
	// Don't rewrite hex container IDs
	if hexIDPattern.MatchString(name) {
		return false
	}
	// Don't rewrite if already prefixed (avoid double-prefixing)
	if strings.HasPrefix(name, prefix+"-") {
		return false
	}
	// Don't rewrite Claudebox system container names (agent containers, proxy)
	if strings.HasPrefix(name, "claudebox-") {
		return false
	}
	return true
}

// rewriteContainerNamesInRequest prefixes container names in Docker API
// requests to prevent name collisions between parallel agent sessions.
//
// This handles:
//   - Container create: rewrites ?name= query parameter
//   - Container operations: rewrites container name in URL path
//   - Network connect/disconnect: rewrites Container field in request body
func rewriteContainerNamesInRequest(rewrite bool, r *http.Request) error {
	if !rewrite {
		return nil
	}

	prefix := lookupComposePrefix(r.RemoteAddr)
	if prefix == "" {
		return nil // Not an agent container or no prefix configured
	}

	pathParts := strings.Split(r.URL.Path, "/")

	// Find the "containers" segment in the path
	containersIdx := -1
	for i, p := range pathParts {
		if p == "containers" {
			containersIdx = i
			break
		}
	}

	if containersIdx >= 0 && containersIdx+1 < len(pathParts) {
		target := pathParts[containersIdx+1]

		if target == "create" && r.Method == http.MethodPost {
			// Container create: rewrite ?name= query parameter
			q := r.URL.Query()
			name := q.Get("name")
			if shouldRewriteName(name, prefix) {
				newName := prefix + "-" + name
				q.Set("name", newName)
				r.URL.RawQuery = q.Encode()
				slog.Debug("rewrote container create name", "from", name, "to", newName)
			}
		} else if !containerListActions[target] {
			// Container operation by name/ID — rewrite the path segment
			if shouldRewriteName(target, prefix) {
				newName := prefix + "-" + target
				pathParts[containersIdx+1] = newName
				r.URL.Path = strings.Join(pathParts, "/")
				slog.Debug("rewrote container reference in path", "from", target, "to", newName, "method", r.Method)
			}
		}
	}

	// Handle network connect/disconnect: POST /networks/{id}/connect|disconnect
	// Body contains {"Container": "<name_or_id>"}
	if r.Method == http.MethodPost {
		for i, p := range pathParts {
			if p == "networks" && i+2 < len(pathParts) {
				action := pathParts[i+2]
				if action == "connect" || action == "disconnect" {
					if err := rewriteNetworkBody(prefix, r); err != nil {
						return err
					}
				}
				break
			}
		}
	}

	return nil
}

// rewriteNetworkBody rewrites the Container field in network connect/disconnect
// request bodies.
func rewriteNetworkBody(prefix string, r *http.Request) error {
	body, err := readAndRestoreBody(r)
	if err != nil {
		return err
	}

	var parsed map[string]any
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil // Can't parse, skip
	}

	containerName, ok := parsed["Container"].(string)
	if !ok || !shouldRewriteName(containerName, prefix) {
		return nil
	}

	newName := prefix + "-" + containerName
	parsed["Container"] = newName

	newBody, err := json.Marshal(parsed)
	if err != nil {
		return err
	}

	r.Body = io.NopCloser(bytes.NewReader(newBody))
	r.ContentLength = int64(len(newBody))
	slog.Debug("rewrote network container reference", "from", containerName, "to", newName)
	return nil
}
