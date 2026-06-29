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
			name:       "fresh project creates config and gitignore",
			wantExit:   0,
			wantFiles:  []string{".claudebox/config.yaml", ".claudebox/Dockerfile", ".claude/.gitignore"},
			wantOutput: []string{"created: ", "config.yaml", "Dockerfile", ".gitignore"},
		},
		{
			name: "already initialized skips config",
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
				// Pre-create .gitignore with sessions/ and learning/
				if err := os.MkdirAll(filepath.Join(dir, ".claude"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, ".claude", ".gitignore"), []byte("sessions/\nlearning/\n"), 0644); err != nil {
					t.Fatal(err)
				}
			},
			wantExit:   0,
			wantOutput: []string{"skip: "},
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

			if tt.setup != nil {
				tt.setup(t, dir)
			}

			getGitRoot := func() (string, error) {
				if tt.notAGitRepo {
					return "", fmt.Errorf("not a git repo")
				}
				return dir, nil
			}

			// Capture stdout
			oldStdout := os.Stdout
			r, w, _ := os.Pipe()
			os.Stdout = w

			exitCode := initCommand(getGitRoot)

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

			// Verify config and Dockerfile content when freshly created
			if tt.name == "fresh project creates config and gitignore" {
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
