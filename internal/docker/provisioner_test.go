package docker

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

type stubProvisioner struct {
	called bool
	err    error
}

func (p *stubProvisioner) Provision(_ string) error {
	p.called = true
	return p.err
}

func TestContextBundleAllPass(t *testing.T) {
	s1 := &stubProvisioner{}
	s2 := &stubProvisioner{}
	b := new(ContextBundle)
	b.Add(s1)
	b.AddOptional(s2)

	if err := b.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if !s1.called {
		t.Error("s1 not called")
	}
	if !s2.called {
		t.Error("s2 not called")
	}
}

func TestContextBundleRequiredAborts(t *testing.T) {
	s1 := &stubProvisioner{err: errors.New("boom")}
	s2 := &stubProvisioner{}
	b := new(ContextBundle)
	b.Add(s1)
	b.Add(s2)

	if err := b.Provision("c"); err == nil {
		t.Fatal("expected error from required provisioner")
	}
	if s2.called {
		t.Error("second provisioner should not be called after required failure")
	}
}

func TestContextBundleOptionalContinues(t *testing.T) {
	s1 := &stubProvisioner{err: errors.New("optional fail")}
	s2 := &stubProvisioner{}
	b := new(ContextBundle)
	b.AddOptional(s1)
	b.Add(s2)

	if err := b.Provision("c"); err != nil {
		t.Fatal(err)
	}
	if !s2.called {
		t.Error("second provisioner should be called even after optional failure")
	}
}

func TestContextBundleOptionalPrintsWarning(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	orig := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = orig }()

	s1 := &stubProvisioner{err: errors.New("optional fail")}
	b := new(ContextBundle)
	b.AddOptional(s1)
	_ = b.Provision("c")

	w.Close()
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, r); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(buf.String(), "warning:") {
		t.Fatalf("expected 'warning:' in stderr, got: %q", buf.String())
	}
}
