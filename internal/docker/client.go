package docker

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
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

func (c *RealCommander) Run(name string, args ...string) (string, string, int, error) {
	cmd := exec.Command(name, args...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return outBuf.String(), errBuf.String(), 1, err
		}
	}
	return outBuf.String(), errBuf.String(), exitCode, nil
}

func (c *RealCommander) RunWithInput(name string, input string, args ...string) (string, string, int, error) {
	cmd := exec.Command(name, args...)
	cmd.Stdin = strings.NewReader(input)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf

	err := cmd.Run()
	exitCode := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			return outBuf.String(), errBuf.String(), 1, err
		}
	}
	return outBuf.String(), errBuf.String(), exitCode, nil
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

// MockCommander records calls and returns canned results.
type MockCommander struct {
	Calls   []MockCall
	Results []MockResult
	idx     int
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

func (m *MockCommander) Run(name string, args ...string) (string, string, int, error) {
	m.Calls = append(m.Calls, MockCall{Name: name, Args: args})
	r := m.next()
	return r.Stdout, r.Stderr, r.ExitCode, r.Err
}

func (m *MockCommander) RunWithInput(name string, input string, args ...string) (string, string, int, error) {
	m.Calls = append(m.Calls, MockCall{Name: name, Args: args, Input: input})
	r := m.next()
	return r.Stdout, r.Stderr, r.ExitCode, r.Err
}

func (m *MockCommander) RunPassthrough(name string, args ...string) error {
	m.Calls = append(m.Calls, MockCall{Name: name, Args: args})
	r := m.next()
	return r.Err
}

func (m *MockCommander) RunInteractive(name string, args ...string) int {
	m.Calls = append(m.Calls, MockCall{Name: name, Args: args})
	r := m.next()
	return r.ExitCode
}
