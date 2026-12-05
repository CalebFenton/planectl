package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/CalebFenton/planectl/internal/plane"
)

// cache resolves the names people type (project identifiers, state and
// label names, emails, "me") to ids, fetching each list at most once per
// invocation.
type cache struct {
	c        *plane.Client
	projects []plane.Project
	members  []plane.User
	me       *plane.User
	states   map[string][]plane.State
	labels   map[string][]plane.Label
	cycles   map[string][]plane.Cycle
	modules  map[string][]plane.Module
}

func newCache(c *plane.Client) *cache {
	return &cache{
		c:       c,
		states:  map[string][]plane.State{},
		labels:  map[string][]plane.Label{},
		cycles:  map[string][]plane.Cycle{},
		modules: map[string][]plane.Module{},
	}
}

func (k *cache) allProjects(ctx context.Context) ([]plane.Project, error) {
	if k.projects == nil {
		p, err := k.c.Projects(ctx)
		if err != nil {
			return nil, err
		}
		k.projects = p
	}
	return k.projects, nil
}

// project finds a project by identifier, name or id.
func (k *cache) project(ctx context.Context, key string) (plane.Project, error) {
	projects, err := k.allProjects(ctx)
	if err != nil {
		return plane.Project{}, err
	}
	for _, p := range projects {
		if strings.EqualFold(p.Identifier, key) || strings.EqualFold(p.Name, key) || p.ID == key {
			return p, nil
		}
	}
	return plane.Project{}, fmt.Errorf("no project %q in workspace %s (planectl project list shows them)", key, k.c.Workspace)
}

func (k *cache) allMembers(ctx context.Context) ([]plane.User, error) {
	if k.members == nil {
		m, err := k.c.Members(ctx)
		if err != nil {
			return nil, err
		}
		k.members = m
	}
	return k.members, nil
}

func (k *cache) whoami(ctx context.Context) (plane.User, error) {
	if k.me == nil {
		u, err := k.c.Me(ctx)
		if err != nil {
			return u, err
		}
		k.me = &u
	}
	return *k.me, nil
}

// user resolves "me", an email, a display name or a full name to a member.
func (k *cache) user(ctx context.Context, key string) (plane.User, error) {
	if strings.EqualFold(key, "me") {
		return k.whoami(ctx)
	}
	members, err := k.allMembers(ctx)
	if err != nil {
		return plane.User{}, err
	}
	for _, u := range members {
		full := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if strings.EqualFold(u.Email, key) || strings.EqualFold(u.DisplayName, key) ||
			strings.EqualFold(full, key) || u.ID == key {
			return u, nil
		}
	}
	return plane.User{}, fmt.Errorf("no workspace member %q (planectl user list shows them)", key)
}

func (k *cache) projectStates(ctx context.Context, projectID string) ([]plane.State, error) {
	if s, ok := k.states[projectID]; ok {
		return s, nil
	}
	s, err := k.c.States(ctx, projectID)
	if err != nil {
		return nil, err
	}
	k.states[projectID] = s
	return s, nil
}

// state resolves a state name of one project.
func (k *cache) state(ctx context.Context, p plane.Project, name string) (plane.State, error) {
	states, err := k.projectStates(ctx, p.ID)
	if err != nil {
		return plane.State{}, err
	}
	var names []string
	for _, s := range states {
		if strings.EqualFold(s.Name, name) || s.ID == name {
			return s, nil
		}
		names = append(names, s.Name)
	}
	return plane.State{}, fmt.Errorf("project %s has no state %q; it has: %s", p.Identifier, name, strings.Join(names, ", "))
}

func (k *cache) projectLabels(ctx context.Context, projectID string) ([]plane.Label, error) {
	if l, ok := k.labels[projectID]; ok {
		return l, nil
	}
	l, err := k.c.Labels(ctx, projectID)
	if err != nil {
		return nil, err
	}
	k.labels[projectID] = l
	return l, nil
}

// label resolves a label name of one project.
func (k *cache) label(ctx context.Context, p plane.Project, name string) (plane.Label, error) {
	labels, err := k.projectLabels(ctx, p.ID)
	if err != nil {
		return plane.Label{}, err
	}
	for _, l := range labels {
		if strings.EqualFold(l.Name, name) || l.ID == name {
			return l, nil
		}
	}
	return plane.Label{}, fmt.Errorf("project %s has no label %q (planectl label list --project %s shows them)", p.Identifier, name, p.Identifier)
}

// cycle resolves a cycle name of one project.
func (k *cache) cycle(ctx context.Context, p plane.Project, name string) (plane.Cycle, error) {
	cycles, ok := k.cycles[p.ID]
	if !ok {
		var err error
		if cycles, err = k.c.Cycles(ctx, p.ID); err != nil {
			return plane.Cycle{}, err
		}
		k.cycles[p.ID] = cycles
	}
	for _, c := range cycles {
		if strings.EqualFold(c.Name, name) || c.ID == name {
			return c, nil
		}
	}
	return plane.Cycle{}, fmt.Errorf("project %s has no cycle %q (planectl cycle list --project %s shows them)", p.Identifier, name, p.Identifier)
}

// module resolves a module name of one project.
func (k *cache) module(ctx context.Context, p plane.Project, name string) (plane.Module, error) {
	modules, ok := k.modules[p.ID]
	if !ok {
		var err error
		if modules, err = k.c.Modules(ctx, p.ID); err != nil {
			return plane.Module{}, err
		}
		k.modules[p.ID] = modules
	}
	for _, m := range modules {
		if strings.EqualFold(m.Name, name) || m.ID == name {
			return m, nil
		}
	}
	return plane.Module{}, fmt.Errorf("project %s has no module %q (planectl module list --project %s shows them)", p.Identifier, name, p.Identifier)
}
