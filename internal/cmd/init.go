package cmd

import (
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const configTemplate = `image: claudebox-agent:latest
resources:
  cpus: 2
  memory: 8g
  tmpfs_size: 2g
network:
  expose_host_ports: []
env: {}
claude:
  model: opus
  max_turns: 50
  system_prompt: ""
  idle_notification: true
  session_capture: true
  continuous_learning: true
provisioning:
  legacy_claude_dir: true
  elements: []
docker:
  testcontainers: false
`

const dockerfileTemplate = `FROM claudebox-agent:latest

# Add project-specific dependencies here, e.g.:
# RUN apt-get update && apt-get install -y postgresql-client
`

// commandRunner executes a command and returns stdout, stderr, and any error.
type commandRunner func(name string, args ...string) (stdout, stderr string, err error)

// execCommandRunner is the production commandRunner using os/exec.
func execCommandRunner(name string, args ...string) (string, string, error) {
	cmd := exec.Command(name, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

// toolVersion describes a development tool to detect on the host.
type toolVersion struct {
	Name    string
	Command string
	Args    []string
	Parse   func(stdout, stderr string) string
}

var defaultTools = []toolVersion{
	{Name: "Java", Command: "java", Args: []string{"-version"}, Parse: firstLineFromStderr},
	{Name: "Node.js", Command: "node", Args: []string{"--version"}, Parse: firstLine},
	{Name: "Python", Command: "python3", Args: []string{"--version"}, Parse: firstLine},
	{Name: "Go", Command: "go", Args: []string{"version"}, Parse: firstLine},
	{Name: "Rust", Command: "rustc", Args: []string{"--version"}, Parse: firstLine},
	{Name: "Ruby", Command: "ruby", Args: []string{"--version"}, Parse: firstLine},
	{Name: ".NET", Command: "dotnet", Args: []string{"--version"}, Parse: firstLine},
}

// firstLine returns the first non-empty line from stdout, falling back to stderr.
func firstLine(stdout, stderr string) string {
	for _, s := range []string{stdout, stderr} {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			return s[:i]
		}
		return s
	}
	return ""
}

// firstLineFromStderr returns the first non-empty line from stderr (java -version writes there).
func firstLineFromStderr(stdout, stderr string) string {
	return firstLine(stderr, stdout)
}

// detectToolVersions runs each tool and returns markdown bullet lines for detected tools.
func detectToolVersions(tools []toolVersion, run commandRunner) []string {
	var results []string
	for _, t := range tools {
		stdout, stderr, err := run(t.Command, t.Args...)
		if err != nil {
			continue
		}
		version := t.Parse(stdout, stderr)
		if version != "" {
			results = append(results, fmt.Sprintf("- **%s**: %s", t.Name, version))
		}
	}
	return results
}

// InitCommand initializes a project for claudebox use.
// Creates .claudebox/config.yaml and copies the claudebox skill into .claude/skills/.
func InitCommand() int {
	return initCommand(execGitRoot, userHomeDir, execCommandRunner)
}

// initCommand is the testable core — accepts functions for git root, home dir, and command runner.
func initCommand(getGitRoot func() (string, error), getHome func() (string, error), runCmd commandRunner) int {
	root, err := getGitRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: not a git repository (or any parent up to mount point)\n")
		return 1
	}

	home, err := getHome()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not determine home directory: %v\n", err)
		return 1
	}

	// 1. Create .claudebox/config.yaml at git root
	cbDir := filepath.Join(root, ".claudebox")
	if err := os.MkdirAll(cbDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not create %s: %v\n", cbDir, err)
		return 1
	}
	configPath := filepath.Join(cbDir, "config.yaml")
	if _, err := os.Stat(configPath); err == nil {
		fmt.Printf("skip: %s already exists\n", configPath)
	} else {
		if err := os.WriteFile(configPath, []byte(configTemplate), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not write %s: %v\n", configPath, err)
			return 1
		}
		fmt.Printf("created: %s\n", configPath)
	}

	// 2. Create .claudebox/Dockerfile if absent
	dockerfilePath := filepath.Join(cbDir, "Dockerfile")
	if _, err := os.Stat(dockerfilePath); err == nil {
		fmt.Printf("skip: %s already exists\n", dockerfilePath)
	} else {
		if err := os.WriteFile(dockerfilePath, []byte(dockerfileTemplate), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not write %s: %v\n", dockerfilePath, err)
			return 1
		}
		fmt.Printf("created: %s\n", dockerfilePath)
	}

	// 3. Ensure .claude/skills/ directory exists
	skillsDir := filepath.Join(root, ".claude", "skills")
	if err := os.MkdirAll(skillsDir, 0755); err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not create %s: %v\n", skillsDir, err)
		return 1
	}

	// 4. Copy ~/.claude/skills/claudebox → .claude/skills/claudebox (always overwrite)
	destDir := filepath.Join(skillsDir, "claudebox")
	srcDir := filepath.Join(home, ".claude", "skills", "claudebox")

	if _, err := os.Stat(srcDir); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "warn: source skill not found at %s, skipping copy\n", srcDir)
	} else if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not stat %s: %v\n", srcDir, err)
		return 1
	} else {
		// Remove existing copy so stale files don't linger
		os.RemoveAll(destDir)
		if err := copyDir(srcDir, destDir); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not copy skill directory: %v\n", err)
			return 1
		}
		fmt.Printf("copied: %s → %s\n", srcDir, destDir)

		// Append detected host tool versions to the copied skill
		versions := detectToolVersions(defaultTools, runCmd)
		if len(versions) > 0 {
			skillFile := filepath.Join(destDir, "SKILL.md")
			f, err := os.OpenFile(skillFile, os.O_APPEND|os.O_WRONLY, 0644)
			if err == nil {
				section := "\n## Host Environment\n\nThe host machine has these development tools installed. When adding system packages to `.claudebox/Dockerfile`, match these versions where possible.\n\n"
				section += strings.Join(versions, "\n") + "\n"
				_, _ = f.WriteString(section)
				f.Close()
			}
		}
	}

	// 5. Copy ~/.claude/skills/continuous-learning → .claude/skills/continuous-learning (always overwrite)
	clDestDir := filepath.Join(skillsDir, "continuous-learning")
	clSrcDir := filepath.Join(home, ".claude", "skills", "continuous-learning")

	if _, err := os.Stat(clSrcDir); os.IsNotExist(err) {
		fmt.Fprintf(os.Stderr, "warn: continuous-learning skill not found at %s, skipping copy\n", clSrcDir)
	} else if err != nil {
		fmt.Fprintf(os.Stderr, "Error: could not stat %s: %v\n", clSrcDir, err)
		return 1
	} else {
		os.RemoveAll(clDestDir)
		if err := copyDir(clSrcDir, clDestDir); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not copy continuous-learning skill: %v\n", err)
			return 1
		}
		fmt.Printf("copied: %s → %s\n", clSrcDir, clDestDir)
	}

	// 6. Create/update .claude/.gitignore with sessions/ and learning/ entries
	gitignorePath := filepath.Join(root, ".claude", ".gitignore")
	requiredEntries := []string{"sessions/", "learning/"}

	if _, err := os.Stat(gitignorePath); err == nil {
		data, readErr := os.ReadFile(gitignorePath)
		if readErr == nil {
			content := string(data)
			existingLines := make(map[string]bool)
			for _, line := range strings.Split(content, "\n") {
				existingLines[strings.TrimSpace(line)] = true
			}
			var added []string
			for _, entry := range requiredEntries {
				if !existingLines[entry] {
					if len(content) > 0 && content[len(content)-1] != '\n' {
						content += "\n"
					}
					content += entry + "\n"
					added = append(added, entry)
				}
			}
			if len(added) > 0 {
				if err := os.WriteFile(gitignorePath, []byte(content), 0644); err != nil {
					fmt.Fprintf(os.Stderr, "Error: could not update %s: %v\n", gitignorePath, err)
					return 1
				}
				fmt.Printf("updated: %s (added %s)\n", gitignorePath, strings.Join(added, ", "))
			} else {
				fmt.Printf("skip: %s already up to date\n", gitignorePath)
			}
		}
	} else {
		content := strings.Join(requiredEntries, "\n") + "\n"
		if err := os.WriteFile(gitignorePath, []byte(content), 0644); err != nil {
			fmt.Fprintf(os.Stderr, "Error: could not write %s: %v\n", gitignorePath, err)
			return 1
		}
		fmt.Printf("created: %s\n", gitignorePath)
	}

	return 0
}

// copyDir recursively copies src directory to dst.
func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)

		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}

		srcFile, err := os.Open(path)
		if err != nil {
			return err
		}
		defer srcFile.Close()

		dstFile, err := os.Create(target)
		if err != nil {
			return err
		}
		defer dstFile.Close()

		_, err = io.Copy(dstFile, srcFile)
		return err
	})
}

// execGitRoot returns the git repository root for the current directory.
func execGitRoot() (string, error) {
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", err
	}
	// Trim trailing newline
	root := string(out)
	if len(root) > 0 && root[len(root)-1] == '\n' {
		root = root[:len(root)-1]
	}
	return root, nil
}

// userHomeDir wraps os.UserHomeDir for test injection.
func userHomeDir() (string, error) {
	return os.UserHomeDir()
}
