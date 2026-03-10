package docker

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"sync"
)

// Commander abstracts command execution for testability.
type Commander interface {
	// Run executes a command and captures output.
	Run(name string, args ...string) (stdout, stderr string, exitCode int, err error)
	// RunWithInput executes a command with stdin input.
	RunWithInput(name string, input string, args ...string) (stdout, stderr string, exitCode int, err error)
	// RunPassthrough executes a command with inherited stdio.
	RunPassthrough(name string, args ...string) error
	// RunInteractive executes a command with full TTY passthrough.
	RunInteractive(name string, args ...string) int
}

// RealCommander shells out to os/exec.
type RealCommander struct{}

// execCapture runs cmd, captures stdout/stderr, and returns (stdout, stderr, exitCode, err).
// A non-zero exit code is not treated as an error; only exec failures are returned as err.
func execCapture(cmd *exec.Cmd) (string, string, int, error) {
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	err := cmd.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return outBuf.String(), errBuf.String(), exitErr.ExitCode(), nil
		}
		return outBuf.String(), errBuf.String(), 1, err
	}
	return outBuf.String(), errBuf.String(), 0, nil
}

func (c *RealCommander) Run(name string, args ...string) (string, string, int, error) {
	return execCapture(exec.Command(name, args...))
}

func (c *RealCommander) RunWithInput(name string, input string, args ...string) (string, string, int, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(input)
	return execCapture(cmd)
}

func (c *RealCommander) RunPassthrough(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func (c *RealCommander) RunInteractive(name string, args ...string) int {
	cmd := exec.Command(name, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	err := cmd.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}

// MockCall records a command invocation.
type MockCall struct {
	Name  string
	Args  []string
	Input string
}

// MockMatcher matches commands by name and argument substring pattern.
// When a call matches, its Result is returned. Times limits how many
// times a matcher can fire (0 = unlimited).
type MockMatcher struct {
	Name   string     // command name (e.g., "docker")
	ArgPat string     // substring match on strings.Join(args, " ")
	Result MockResult
	Times  int // max matches (0 = unlimited)
	matched int
}

// MockCommander records calls and returns canned results.
// Matchers are tried first (first-match wins); if none match, sequential Results are used.
type MockCommander struct {
	Calls    []MockCall
	Results  []MockResult
	Matchers []MockMatcher
	mu       sync.Mutex
	idx      int
}

// MockResult defines what a mock command returns.
type MockResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	Err      error
}

func (m *MockCommander) next() MockResult {
	if m.idx >= len(m.Results) {
		return MockResult{}
	}
	r := m.Results[m.idx]
	m.idx++
	return r
}

func (m *MockCommander) tryMatchers(call MockCall) (MockResult, bool) {
	joined := strings.Join(call.Args, " ")
	for i := range m.Matchers {
		mat := &m.Matchers[i]
		if mat.Times > 0 && mat.matched >= mat.Times {
			continue
		}
		if mat.Name != "" && mat.Name != call.Name {
			continue
		}
		if mat.ArgPat != "" && !strings.Contains(joined, mat.ArgPat) {
			continue
		}
		mat.matched++
		return mat.Result, true
	}
	return MockResult{}, false
}

func (m *MockCommander) record(call MockCall) MockResult {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Calls = append(m.Calls, call)
	if r, ok := m.tryMatchers(call); ok {
		return r
	}
	return m.next()
}

func (m *MockCommander) Run(name string, args ...string) (string, string, int, error) {
	r := m.record(MockCall{Name: name, Args: args})
	return r.Stdout, r.Stderr, r.ExitCode, r.Err
}

func (m *MockCommander) RunWithInput(name string, input string, args ...string) (string, string, int, error) {
	r := m.record(MockCall{Name: name, Args: args, Input: input})
	return r.Stdout, r.Stderr, r.ExitCode, r.Err
}

func (m *MockCommander) RunPassthrough(name string, args ...string) error {
	r := m.record(MockCall{Name: name, Args: args})
	return r.Err
}

func (m *MockCommander) RunInteractive(name string, args ...string) int {
	r := m.record(MockCall{Name: name, Args: args})
	return r.ExitCode
}
