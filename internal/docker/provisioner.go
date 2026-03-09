package docker

import (
	"fmt"
	"os"
)

// Provisioner provisions one element of Claude Code context into a container.
type Provisioner interface {
	Provision(containerName string) error
}

// ContextBundle sequences Provisioners. Required ones abort on failure; optional ones warn.
type ContextBundle struct{ items []bundleItem }

type bundleItem struct {
	p        Provisioner
	required bool
}

// Add adds a required provisioner. An error from it aborts the bundle.
func (b *ContextBundle) Add(p Provisioner) *ContextBundle {
	b.items = append(b.items, bundleItem{p, true})
	return b
}

// AddOptional adds an optional provisioner. An error from it prints a warning and continues.
func (b *ContextBundle) AddOptional(p Provisioner) *ContextBundle {
	b.items = append(b.items, bundleItem{p, false})
	return b
}

// Provision runs all provisioners in order.
func (b *ContextBundle) Provision(containerName string) error {
	for _, item := range b.items {
		if err := item.p.Provision(containerName); err != nil {
			if item.required {
				return err
			}
			fmt.Fprintf(os.Stderr, "warning: %v\n", err)
		}
	}
	return nil
}
