package cli

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/CalebFenton/planectl/internal/plane"
)

// cache resolves the names people type (project identifiers, state and
// label names, emails, "me") to objects, fetching each list at most once
// per invocation.
type cache struct {
	client   *plane.Client
	me       *plane.User
	projects []plane.Project
	members  []plane.User
	states   perProject[plane.State]
	labels   perProject[plane.Label]
	cycles   perProject[plane.Cycle]
	modules  perProject[plane.Module]
}

func newCache(c *plane.Client) *cache {
	return &cache{
		client: c,
		states: perProject[plane.State]{}, labels: perProject[plane.Label]{},
		cycles: perProject[plane.Cycle]{}, modules: perProject[plane.Module]{},
	}
}

// perProject holds one list per project id.
type perProject[T any] map[string][]T

func (m perProject[T]) get(ctx context.Context, projectID string, fetch func(context.Context, string) ([]T, error)) ([]T, error) {
	if items, ok := m[projectID]; ok {
		return items, nil
	}
	items, err := fetch(ctx, projectID)
	if err == nil {
		m[projectID] = items
	}
	return items, err
}

// find returns the item whose id is key, or the one item with a name equal
// to key ignoring case. listCmd is the command that lists the candidates.
func find[T any](items []T, key, kind, where, listCmd string, keys func(T) (id string, names []string)) (T, error) {
	var zero T
	var named []T
	for _, item := range items {
		id, names := keys(item)
		if id == key {
			return item, nil
		}
		if slices.ContainsFunc(names, func(n string) bool { return n != "" && strings.EqualFold(n, key) }) {
			named = append(named, item)
		}
	}
	switch len(named) {
	case 1:
		return named[0], nil
	case 0:
		return zero, fmt.Errorf("%s has no %s %q (%s lists them)", where, kind, key, listCmd)
	default:
		return zero, fmt.Errorf("%s has %d %ss named %q; use the id (%s lists them)", where, len(named), kind, key, listCmd)
	}
}

func (c *cache) allProjects(ctx context.Context) ([]plane.Project, error) {
	if c.projects == nil {
		projects, err := c.client.Projects(ctx)
		if err != nil {
			return nil, err
		}
		c.projects = projects
	}
	return c.projects, nil
}

// project finds a project by identifier, name or id.
func (c *cache) project(ctx context.Context, key string) (plane.Project, error) {
	projects, err := c.allProjects(ctx)
	if err != nil {
		return plane.Project{}, err
	}
	return find(projects, key, "project", "workspace "+c.client.Workspace, "planectl project list",
		func(p plane.Project) (string, []string) { return p.ID, []string{p.Identifier, p.Name} })
}

func (c *cache) allMembers(ctx context.Context) ([]plane.User, error) {
	if c.members == nil {
		members, err := c.client.Members(ctx)
		if err != nil {
			return nil, err
		}
		c.members = members
	}
	return c.members, nil
}

func (c *cache) whoami(ctx context.Context) (plane.User, error) {
	if c.me == nil {
		u, err := c.client.Me(ctx)
		if err != nil {
			return u, err
		}
		c.me = &u
	}
	return *c.me, nil
}

// user resolves "me", an email, a display name or a full name to a member.
func (c *cache) user(ctx context.Context, key string) (plane.User, error) {
	if strings.EqualFold(key, "me") {
		return c.whoami(ctx)
	}
	members, err := c.allMembers(ctx)
	if err != nil {
		return plane.User{}, err
	}
	return find(members, key, "member", "workspace "+c.client.Workspace, "planectl user list",
		func(u plane.User) (string, []string) {
			return u.ID, []string{u.Email, u.DisplayName, strings.TrimSpace(u.FirstName + " " + u.LastName)}
		})
}

func (c *cache) projectStates(ctx context.Context, projectID string) ([]plane.State, error) {
	return c.states.get(ctx, projectID, c.client.States)
}

func (c *cache) state(ctx context.Context, p plane.Project, name string) (plane.State, error) {
	states, err := c.projectStates(ctx, p.ID)
	if err != nil {
		return plane.State{}, err
	}
	return find(states, name, "state", "project "+p.Identifier, "planectl state list -P "+p.Identifier,
		func(s plane.State) (string, []string) { return s.ID, []string{s.Name} })
}

func (c *cache) projectLabels(ctx context.Context, projectID string) ([]plane.Label, error) {
	return c.labels.get(ctx, projectID, c.client.Labels)
}

func (c *cache) label(ctx context.Context, p plane.Project, name string) (plane.Label, error) {
	labels, err := c.projectLabels(ctx, p.ID)
	if err != nil {
		return plane.Label{}, err
	}
	return find(labels, name, "label", "project "+p.Identifier, "planectl label list -P "+p.Identifier,
		func(l plane.Label) (string, []string) { return l.ID, []string{l.Name} })
}

func (c *cache) cycle(ctx context.Context, p plane.Project, name string) (plane.Cycle, error) {
	cycles, err := c.cycles.get(ctx, p.ID, c.client.Cycles)
	if err != nil {
		return plane.Cycle{}, err
	}
	return find(cycles, name, "cycle", "project "+p.Identifier, "planectl cycle list -P "+p.Identifier,
		func(c plane.Cycle) (string, []string) { return c.ID, []string{c.Name} })
}

func (c *cache) module(ctx context.Context, p plane.Project, name string) (plane.Module, error) {
	modules, err := c.modules.get(ctx, p.ID, c.client.Modules)
	if err != nil {
		return plane.Module{}, err
	}
	return find(modules, name, "module", "project "+p.Identifier, "planectl module list -P "+p.Identifier,
		func(m plane.Module) (string, []string) { return m.ID, []string{m.Name} })
}
