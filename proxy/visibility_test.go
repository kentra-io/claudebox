package main

import "testing"

// These tests exercise containerVisibleToRequester, the pure, side-effect-free
// core of the project- and worktree-scoped visibility rule. Like the other
// proxy tests they have no Docker/HTTP dependency and run under the same
// overlay-onto-wollomatic harness (see the note in bindmounts_test.go).

func TestIsNetworkAttachVerb(t *testing.T) {
	cases := map[string]bool{
		"connect":    true,
		"disconnect": true, // regression: disconnect must be gated, not just connect
		"create":     false,
		"json":       false,
		"prune":      false,
		"":           false,
	}
	for verb, want := range cases {
		if got := isNetworkAttachVerb(verb); got != want {
			t.Errorf("isNetworkAttachVerb(%q) = %v, want %v", verb, got, want)
		}
	}
}

func TestContainerVisibleToRequester(t *testing.T) {
	const projA = "/Users/testuser/code/project-a"
	const projB = "/Users/testuser/code/project-b"

	cases := []struct {
		name                      string
		reqProject, reqWorktree   string
		candProject, candWorktree string
		want                      bool
	}{
		{
			name:       "system container (no worktree label) always visible",
			reqProject: projA, reqWorktree: "main",
			candProject: "", candWorktree: "",
			want: true,
		},
		{
			name:       "own box (same project + worktree) visible",
			reqProject: projA, reqWorktree: "main",
			candProject: projA, candWorktree: "main",
			want: true,
		},
		{
			// The H2 regression: two projects both run from their git root
			// share worktree="main". A worktree-only check would leak them to
			// each other; the project-path scope must hide them.
			name:       "different project, same worktree name hidden",
			reqProject: projA, reqWorktree: "main",
			candProject: projB, candWorktree: "main",
			want: false,
		},
		{
			name:       "same project, different worktree hidden",
			reqProject: projA, reqWorktree: "main",
			candProject: projA, candWorktree: "change-a",
			want: false,
		},
		{
			name:       "different project and worktree hidden",
			reqProject: projA, reqWorktree: "main",
			candProject: projB, candWorktree: "change-b",
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := containerVisibleToRequester(tc.reqProject, tc.reqWorktree, tc.candProject, tc.candWorktree)
			if got != tc.want {
				t.Errorf("containerVisibleToRequester(%q,%q,%q,%q) = %v, want %v",
					tc.reqProject, tc.reqWorktree, tc.candProject, tc.candWorktree, got, tc.want)
			}
		})
	}
}
