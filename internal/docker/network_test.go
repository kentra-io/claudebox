package docker

import "testing"

func TestEnsureNetworkCreatesWhenMissing(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 1}, // network inspect → not found
			{ExitCode: 0}, // network create → success
		},
	}

	err := EnsureNetwork(mock, "claudebox-net")
	if err != nil {
		t.Fatal(err)
	}

	if len(mock.Calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(mock.Calls))
	}
	if mock.Calls[1].Args[1] != "create" {
		t.Fatalf("expected create, got %v", mock.Calls[1].Args)
	}
}

func TestEnsureNetworkSkipsWhenExists(t *testing.T) {
	mock := &MockCommander{
		Results: []MockResult{
			{ExitCode: 0}, // network inspect → exists
		},
	}

	err := EnsureNetwork(mock, "claudebox-net")
	if err != nil {
		t.Fatal(err)
	}

	if len(mock.Calls) != 1 {
		t.Fatalf("expected 1 call (inspect only), got %d", len(mock.Calls))
	}
}
