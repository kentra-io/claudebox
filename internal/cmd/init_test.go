package cmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// mockRunner returns a commandRunner that returns predefined results.
func mockRunner(results map[string][2]string) commandRunner {
	return func(name string, args ...string) (string, string, error) {
		if r, ok := results[name]; ok {
			return r[0], r[1], nil
		}
		return "", "", exec.ErrNotFound
	}
}

// noToolsRunner is a commandRunner where no tools are found.
func noToolsRunner(name string, args ...string) (string, string, error) {
	return "", "", exec.ErrNotFound
}

func TestInitCommand(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(t *testing.T, dir string) // runs before init
		wantExit    int
		wantFiles   []string // paths relative to dir that should exist
		wantOutput  []string // substrings expected in stdout
		notAGitRepo bool
	}{
		{
			name:       "fresh project creates config and skill copy",
			wantExit:   0,
			wantFiles:  []string{".claudebox/config.yaml", ".claudebox/Dockerfile", ".claude/skills/claudebox", ".claude/.gitignore"},
			wantOutput: []string{"created: ", "config.yaml", "Dockerfile", ".claude/skills/claudebox", ".gitignore"},
		},
		{
			name: "already initialized skips config but overwrites skill",
			setup: func(t *testing.T, dir string) {
				// Pre-create config and Dockerfile
				if err := os.MkdirAll(filepath.Join(dir, ".claudebox"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".claudebox", "config.yaml"), []byte("image: test\n"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".claudebox", "Dockerfile"), []byte("FROM test\n"), 0644); err != nil {
					t.Fatal(err)
				}
				// Pre-create skill directory with stale content
				skillDir := filepath.Join(dir, ".claude", "skills", "claudebox")
				if err := os.MkdirAll(skillDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("# old version\n"), 0644); err != nil {
					t.Fatal(err)
				}
				// Pre-create .gitignore with sessions/ and learning/
				if err := os.WriteFile(filepath.Join(dir, ".claude", ".gitignore"), []byte("sessions/\nlearning/\n"), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantExit:   0,
			wantOutput: []string{"skip: ", "copied: "},
		},
		{
			name: "config exists but no skill copies skill only",
			setup: func(t *testing.T, dir string) {
				if err := os.MkdirAll(filepath.Join(dir, ".claudebox"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".claudebox", "config.yaml"), []byte("image: test\n"), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantExit:   0,
			wantFiles:  []string{".claude/skills/claudebox"},
			wantOutput: []string{"skip: ", "copied: "},
		},
		{
			name: "existing gitignore without sessions appends entry",
			setup: func(t *testing.T, dir string) {
				claudeDir := filepath.Join(dir, ".claude")
				if err := os.MkdirAll(claudeDir, 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(claudeDir, ".gitignore"), []byte("*.log\n"), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantExit:   0,
			wantOutput: []string{"updated: ", "sessions/", "learning/"},
		},
		{
			name:        "not a git repo prints error",
			notAGitRepo: true,
			wantExit:    1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			home := filepath.Join(dir, "fakehome")
			// Create source skill directory with a test file so copyDir has something to copy
			srcSkillDir := filepath.Join(home, ".claude", "skills", "claudebox")
			if err := os.MkdirAll(srcSkillDir, 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(srcSkillDir, "SKILL.md"), []byte("# test skill\n"), 0644); err != nil {
				t.Fatal(err)
			}

			if tt.setup != nil {
				tt.setup(t, dir)
			}

			getGitRoot := func() (string, error) {
				if tt.notAGitRepo {
					return "", fmt.Errorf("not a git repo")
				}
				return dir, nil
			}
			getHome := func() (string, error) {
				return home, nil
			}

			// Capture stdout
			oldStdout := os.Stdout
			r, w, _ := os.Pipe()
			os.Stdout = w

			exitCode := initCommand(getGitRoot, getHome, noToolsRunner)

			w.Close()
			var buf [4096]byte
			n, _ := r.Read(buf[:])
			os.Stdout = oldStdout
			output := string(buf[:n])

			if exitCode != tt.wantExit {
				t.Errorf("exit code = %d, want %d", exitCode, tt.wantExit)
			}

			for _, f := range tt.wantFiles {
				path := filepath.Join(dir, f)
				if _, err := os.Lstat(path); err != nil {
					t.Errorf("expected file %s to exist", f)
				}
			}

			for _, sub := range tt.wantOutput {
				if !strings.Contains(output, sub) {
					t.Errorf("output %q missing expected substring %q", output, sub)
				}
			}

			// Verify config, Dockerfile, and skill copy content when freshly created
			if tt.name == "fresh project creates config and skill copy" {
				data, err := os.ReadFile(filepath.Join(dir, ".claudebox", "config.yaml"))
				if err != nil {
					t.Fatal(err)
				}
				if string(data) != configTemplate {
					t.Error("config content does not match template")
				}

				dfData, err := os.ReadFile(filepath.Join(dir, ".claudebox", "Dockerfile"))
				if err != nil {
					t.Fatal(err)
				}
				if string(dfData) != dockerfileTemplate {
					t.Errorf("Dockerfile content = %q, want %q", string(dfData), dockerfileTemplate)
				}

				// Verify skill was copied (not a symlink) and no version section (noToolsRunner)
				skillFile := filepath.Join(dir, ".claude", "skills", "claudebox", "SKILL.md")
				copiedData, err := os.ReadFile(skillFile)
				if err != nil {
					t.Fatalf("expected copied skill file at %s: %v", skillFile, err)
				}
				if string(copiedData) != "# test skill\n" {
					t.Errorf("copied skill content = %q, want %q", string(copiedData), "# test skill\n")
				}
				if strings.Contains(string(copiedData), "Host Environment") {
					t.Error("should not append Host Environment when no tools detected")
				}

				// Verify .gitignore content
				giData, err := os.ReadFile(filepath.Join(dir, ".claude", ".gitignore"))
				if err != nil {
					t.Fatal(err)
				}
				if string(giData) != "sessions/\nlearning/\n" {
					t.Errorf(".gitignore content = %q, want %q", string(giData), "sessions/\nlearning/\n")
				}
			}
		})
	}
}

func TestInitAppendsHostVersions(t *testing.T) {
	dir := t.TempDir()
	home := filepath.Join(dir, "fakehome")
	srcSkillDir := filepath.Join(home, ".claude", "skills", "claudebox")
	os.MkdirAll(srcSkillDir, 0755)
	os.WriteFile(filepath.Join(srcSkillDir, "SKILL.md"), []byte("# test skill\n"), 0644)

	runner := mockRunner(map[string][2]string{
		"node":    {"v22.4.0\n", ""},
		"python3": {"Python 3.12.3\n", ""},
		"java":    {"", "openjdk version \"21.0.2\" 2024-01-16\n"},
	})

	oldStdout := os.Stdout
	_, w, _ := os.Pipe()
	os.Stdout = w

	exitCode := initCommand(
		func() (string, error) { return dir, nil },
		func() (string, error) { return home, nil },
		runner,
	)

	w.Close()
	os.Stdout = oldStdout

	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}

	skillFile := filepath.Join(dir, ".claude", "skills", "claudebox", "SKILL.md")
	data, err := os.ReadFile(skillFile)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)

	if !strings.Contains(content, "## Host Environment") {
		t.Error("skill should contain Host Environment section")
	}
	if !strings.Contains(content, "**Node.js**: v22.4.0") {
		t.Error("skill should contain Node.js version")
	}
	if !strings.Contains(content, "**Python**: Python 3.12.3") {
		t.Error("skill should contain Python version")
	}
	if !strings.Contains(content, "**Java**: openjdk version") {
		t.Error("skill should contain Java version from stderr")
	}
	if strings.Contains(content, "**Go**") {
		t.Error("skill should not contain Go (not in mock)")
	}
}

func TestDetectToolVersions(t *testing.T) {
	runner := mockRunner(map[string][2]string{
		"node": {"v22.4.0\n", ""},
		"go":   {"go version go1.22.4 darwin/arm64\n", ""},
	})

	results := detectToolVersions(defaultTools, runner)

	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d: %v", len(results), results)
	}
	if !strings.Contains(results[0], "**Node.js**: v22.4.0") {
		t.Errorf("unexpected result[0]: %s", results[0])
	}
	if !strings.Contains(results[1], "**Go**: go version go1.22.4") {
		t.Errorf("unexpected result[1]: %s", results[1])
	}
}

func TestFirstLine(t *testing.T) {
	tests := []struct {
		stdout, stderr, want string
	}{
		{"v22.4.0\n", "", "v22.4.0"},
		{"line1\nline2\n", "", "line1"},
		{"", "fallback\n", "fallback"},
		{"", "", ""},
		{"  \n", "actual\n", "actual"},
	}
	for _, tt := range tests {
		got := firstLine(tt.stdout, tt.stderr)
		if got != tt.want {
			t.Errorf("firstLine(%q, %q) = %q, want %q", tt.stdout, tt.stderr, got, tt.want)
		}
	}
}
