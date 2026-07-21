package main

import "testing"

func TestParseRunFlags(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantDetach bool
		wantErr    bool
	}{
		{"no args stays interactive", nil, false, false},
		{"long detach flag", []string{"--detach"}, true, false},
		{"short detach flag", []string{"-d"}, true, false},
		{"unknown flag errors", []string{"--nope"}, false, true},
		{"detach plus unknown errors", []string{"-d", "--bogus"}, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			detach, err := parseRunFlags(tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err == nil && detach != tt.wantDetach {
				t.Fatalf("detach = %v, want %v", detach, tt.wantDetach)
			}
		})
	}
}
