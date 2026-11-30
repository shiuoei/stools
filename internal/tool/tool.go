// Package tool defines the UI-independent contract for built-in tools.
package tool

import (
	"context"
	"fmt"
	"slices"
)

const MaxInputBytes = 1 << 20

type Info struct {
	ID          string
	Name        string
	Description string
	Category    string
}

// Tool must honor cancellation. Inputs and results are never logged or persisted.
type Tool interface {
	Info() Info
	Run(context.Context, string) (string, error)
}

// Registry is constructed once at startup and read-only afterwards.
type Registry struct {
	ordered []Tool
	byID    map[string]Tool
}

func NewRegistry(tools ...Tool) (*Registry, error) {
	r := &Registry{byID: make(map[string]Tool, len(tools))}
	for _, t := range tools {
		if t == nil || t.Info().ID == "" || t.Info().Name == "" {
			return nil, fmt.Errorf("tool ID and name must be set")
		}
		id := t.Info().ID
		if _, exists := r.byID[id]; exists {
			return nil, fmt.Errorf("duplicate tool ID %q", id)
		}
		r.byID[id] = t
		r.ordered = append(r.ordered, t)
	}
	return r, nil
}

func (r *Registry) List() []Tool { return slices.Clone(r.ordered) }

func (r *Registry) Get(id string) (Tool, bool) {
	t, ok := r.byID[id]
	return t, ok
}
