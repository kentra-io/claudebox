package cmd

import (
	"testing"
)

func TestCompletionBash(t *testing.T) {
	exitCode := CompletionCommand("bash")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}

func TestCompletionZsh(t *testing.T) {
	exitCode := CompletionCommand("zsh")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}

func TestCompletionFish(t *testing.T) {
	exitCode := CompletionCommand("fish")
	if exitCode != 0 {
		t.Fatalf("expected exit 0, got %d", exitCode)
	}
}

func TestCompletionUnknown(t *testing.T) {
	exitCode := CompletionCommand("powershell")
	if exitCode != 1 {
		t.Fatalf("expected exit 1 for unknown shell, got %d", exitCode)
	}
}

func TestCompletionEmpty(t *testing.T) {
	exitCode := CompletionCommand("")
	if exitCode != 1 {
		t.Fatalf("expected exit 1 for empty shell, got %d", exitCode)
	}
}
