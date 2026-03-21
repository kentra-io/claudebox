package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
			name:       "fresh project creates config and symlink",
			wantExit:   0,
			wantFiles:  []string{".claudebox/config.yaml", ".claude/skills/claudebox", ".claude/.gitignore"},
			wantOutput: []string{"created: ", "config.yaml", ".claude/skills/claudebox", ".gitignore"},
		},
		{
			name: "already initialized skips everything",
			setup: func(t *testing.T, dir string) {
				// Pre-create config
				if err := os.MkdirAll(filepath.Join(dir, ".claudebox"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".claudebox", "config.yaml"), []byte("image: test\n"), 0644); err != nil {
					t.Fatal(err)
				}
				// Pre-create symlink
				skillsDir := filepath.Join(dir, ".claude", "skills")
				if err := os.MkdirAll(skillsDir, 0755); err != nil {
					t.Fatal(err)
				}
				home := filepath.Join(dir, "fakehome")
				target := filepath.Join(home, ".claude", "skills", "claudebox")
				if err := os.Symlink(target, filepath.Join(skillsDir, "claudebox")); err != nil {
					t.Fatal(err)
				}
				// Pre-create .gitignore with sessions/
				if err := os.WriteFile(filepath.Join(dir, ".claude", ".gitignore"), []byte("sessions/\n"), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantExit:   0,
			wantOutput: []string{"skip: "},
		},
		{
			name: "config exists but no symlink creates symlink only",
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
			wantOutput: []string{"skip: ", "created: "},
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
			wantOutput: []string{"updated: ", "sessions/"},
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
			if err := os.MkdirAll(home, 0755); err != nil {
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

			exitCode := initCommand(getGitRoot, getHome)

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

			// Verify config content when freshly created
			if tt.name == "fresh project creates config and symlink" {
				data, err := os.ReadFile(filepath.Join(dir, ".claudebox", "config.yaml"))
				if err != nil {
					t.Fatal(err)
				}
				if string(data) != configTemplate {
					t.Error("config content does not match template")
				}

				// Verify symlink target
				target, err := os.Readlink(filepath.Join(dir, ".claude", "skills", "claudebox"))
				if err != nil {
					t.Fatal(err)
				}
				expected := filepath.Join(home, ".claude", "skills", "claudebox")
				if target != expected {
					t.Errorf("symlink target = %q, want %q", target, expected)
				}

				// Verify .gitignore content
				giData, err := os.ReadFile(filepath.Join(dir, ".claude", ".gitignore"))
				if err != nil {
					t.Fatal(err)
				}
				if string(giData) != "sessions/\n" {
					t.Errorf(".gitignore content = %q, want %q", string(giData), "sessions/\n")
				}
			}
		})
	}
}
