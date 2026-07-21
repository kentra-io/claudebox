package main

import (
	"fmt"
	"os"
	"path/filepath"

	"kentra.io/claudebox/internal/cmd"
	"kentra.io/claudebox/internal/config"
	"kentra.io/claudebox/internal/docker"
	"kentra.io/claudebox/internal/naming"
)

const helpText = `claudebox — run Claude Code in sandboxed Docker containers

Usage:
  cb run              Create container (if needed) and start a Claude session
  cb run --detach     Ensure the container exists/provisioned, print its name, and exit
                      (no interactive session; for non-interactive callers)
  cb shell            Open interactive bash in the container
  cb attach           Resume a Claude session (claude --resume)
  cb exec <box> <cmd> [args...]  Run a command in a running box non-interactively
                      (e.g. cb exec mybox claude -p "..." --output-format stream-json)
  cb list             List all claudebox containers
  cb destroy [name]   Remove a container (default: current project)
  cb build            Build proxy and agent Docker images
  cb login            Re-provision credentials into the running container
  cb init             Initialize project (.claudebox/config.yaml + skill symlink)
  cb worktree create <branch>  Create a git worktree at .worktrees/<branch>
  cb worktree ls               List all git worktrees
  cb worktree merge <branch>   Merge worktree branch into current branch
  cb worktree rm <branch>      Remove a worktree and delete its branch
  cb worktree prune            Remove all merged worktrees
  cb completion [bash|zsh|fish]  Print shell completion script
  cb guard [--force]   Check for active sessions before destructive operations

Options:
  --help, -h          Show this help message
  --version, -v       Show version

Aliases:
  run     (default when no command given)
  ls      → list
  rm      → destroy
  wt      → worktree
`

const version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return runDefault(false)
	}

	switch args[0] {
	case "--help", "-h":
		fmt.Print(helpText)
		return 0

	case "--version", "-v":
		fmt.Printf("claudebox %s\n", version)
		return 0

	case "run":
		detach, err := parseRunFlags(args[1:])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\nUsage: cb run [--detach|-d]\n", err)
			return 1
		}
		return runDefault(detach)

	case "shell":
		return cmd.ShellCommand(realCmd())

	case "attach":
		return cmd.AttachCommand(realCmd())

	case "exec":
		execArgs, err := cmd.ParseExecArgs(args[1:])
		if err != nil {
			fmt.Fprintf(os.Stderr, "%v\nUsage: cb exec [--workdir <path>] [-e KEY=VAL ...] <box> <command> [args...]\n", err)
			return 1
		}
		return cmd.ExecCommand(realCmd(), execArgs)

	case "list", "ls":
		return cmd.ListCommand(realCmd())

	case "destroy", "rm":
		target := ""
		if len(args) > 1 {
			target = args[1]
		}
		return cmd.DestroyCommand(realCmd(), target)

	case "login":
		return cmd.LoginCommand(realCmd())

	case "init":
		return cmd.InitCommand()

	case "build":
		// Check for claudebox source tree first (proxy/ + container/ Dockerfiles).
		root, isSource := findClaudeboxRoot()
		if isSource {
			if rc := cmd.BuildCommand(realCmd(), root); rc != 0 {
				return rc
			}
			// Also build project image if .claudebox/Dockerfile exists in the source tree.
			if projectRoot, found := config.FindClaudeboxDir(""); found {
				dockerfile := filepath.Join(projectRoot, ".claudebox", "Dockerfile")
				if _, err := os.Stat(dockerfile); err == nil {
					return cmd.BuildProjectImageCommand(realCmd(), projectRoot, naming.CanonicalProjectRoot(projectRoot))
				}
			}
			return 0
		}
		if projectRoot, found := config.FindClaudeboxDir(""); found {
			dockerfile := filepath.Join(projectRoot, ".claudebox", "Dockerfile")
			if _, err := os.Stat(dockerfile); err == nil {
				return cmd.BuildProjectImageCommand(realCmd(), projectRoot, naming.CanonicalProjectRoot(projectRoot))
			}
		}
		fmt.Fprintln(os.Stderr, "Nothing to build. To build a project-specific image, create .claudebox/Dockerfile.\nTo build base images, run 'cb build' from the claudebox source tree.")
		return 1

	case "worktree", "wt":
		action := ""
		branch := ""
		if len(args) > 1 {
			action = args[1]
		}
		if len(args) > 2 {
			branch = args[2]
		}
		return cmd.WorktreeCommand(realCmd(), action, branch)

	case "guard":
		force := len(args) > 1 && args[1] == "--force"
		return cmd.GuardCommand(realCmd(), force)

	case "completion":
		shell := ""
		if len(args) > 1 {
			shell = args[1]
		}
		return cmd.CompletionCommand(shell)

	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\nRun 'cb --help' for usage.\n", args[0])
		return 1
	}
}

func runDefault(detach bool) int {
	c := realCmd()
	cfg, err := config.Load("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		return 1
	}
	return cmd.RunCommand(c, cfg, cmd.RunOpts{Detach: detach})
}

// parseRunFlags parses trailing args to `cb run`. Only --detach/-d is
// recognized; any other token is an error. Bare `cb`/`cb run` → detach=false.
func parseRunFlags(args []string) (bool, error) {
	detach := false
	for _, a := range args {
		switch a {
		case "--detach", "-d":
			detach = true
		default:
			return false, fmt.Errorf("unknown flag for run: %s", a)
		}
	}
	return detach, nil
}

func realCmd() docker.Commander {
	return &docker.RealCommander{}
}

// findClaudeboxRoot returns the directory containing this binary's source.
// For development: walk up from cwd looking for proxy/ and container/ dirs.
// For installed binary: use the binary's own directory.
func findClaudeboxRoot() (string, bool) {
	// Try from binary location first
	exe, err := os.Executable()
	if err == nil {
		dir := filepath.Dir(exe)
		if isClaudeboxRoot(dir) {
			return dir, true
		}
	}

	// Walk up from cwd
	cwd, err := os.Getwd()
	if err != nil {
		return "", false
	}

	dir := cwd
	for {
		if isClaudeboxRoot(dir) {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}

	return "", false
}

func isClaudeboxRoot(dir string) bool {
	_, err1 := os.Stat(filepath.Join(dir, "proxy", "Dockerfile"))
	_, err2 := os.Stat(filepath.Join(dir, "container", "Dockerfile"))
	return err1 == nil && err2 == nil
}
