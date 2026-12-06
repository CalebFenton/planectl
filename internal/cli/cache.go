package cli

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/CalebFenton/planectl/internal/plane"
)

// cache resolves the names people type to objects, fetching each list at
// most once per invocation.
type cache struct {
	client   *plane.Client
	me       *plane.User
	projects []plane.Project
	members  []plane.User
	states   perProject[plane.State]
	labels   perProject[plane.Label]
	cycles   perProject[plane.Cycle]
	modules  perProject[plane.Module]

	archivedCycles  perProject[plane.Cycle]
	archivedModules perProject[plane.Module]
}

// perProject holds one list per project id.
type perProject[T any] map[string][]T

// get returns a project's list, fetching it on first use.
func (m *perProject[T]) get(ctx context.Context, projectID string, fetch func(context.Context, string) ([]T, error)) ([]T, error) {
	if items, ok := (*m)[projectID]; ok {
		return items, nil
	}
	items, err := fetch(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if *m == nil {
		*m = perProject[T]{}
	}
	(*m)[projectID] = items
	return items, nil
}

// maxChoices is how many names a lookup miss lists; past it, the miss
// names the command that lists them.
const maxChoices = 20

// find returns the item whose id is key, or the one item with a name equal
// to key ignoring case. A miss lists the candidates' first names.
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
		switch {
		case len(items) == 0:
			return zero, notFoundf("%s has no %s %q; it has no %ss", where, kind, key, kind)
		case len(items) > maxChoices:
			return zero, notFoundf("%s has no %s %q (%s lists them)", where, kind, key, listCmd)
		}
		choices := make([]string, len(items))
		for i, item := range items {
			id, names := keys(item)
			choices[i] = cmp.Or(cmp.Or(names...), id)
		}
		return zero, notFoundf("%s has no %s %q; available: %s", where, kind, key, strings.Join(choices, ", "))
	default:
		ids := make([]string, len(named))
		for i, item := range named {
			ids[i], _ = keys(item)
		}
		return zero, usagef("%s has %d %ss named %q; use one of their ids: %s", where, len(named), kind, key, strings.Join(ids, ", "))
	}
}

func findInProject[T any](
	ctx context.Context, m *perProject[T], fetch func(context.Context, string) ([]T, error),
	p plane.Project, key, kind string, idName func(T) (string, string),
) (T, error) {
	items, err := m.get(ctx, p.ID, fetch)
	if err != nil {
		var zero T
		return zero, err
	}
	base, archived := strings.CutPrefix(kind, "archived ")
	listCmd := "planectl " + base + " list -P " + p.Identifier
	if archived {
		listCmd += " --archived"
	}
	return find(items, key, kind, "project "+p.Identifier, listCmd,
		func(item T) (string, []string) {
			id, name := idName(item)
			return id, []string{name}
		})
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

func (c *cache) project(ctx context.Context, key string) (plane.Project, error) {
	projects, err := c.allProjects(ctx)
	if err != nil {
		return plane.Project{}, err
	}
	return find(projects, key, "project", "workspace "+c.client.Workspace, "planectl project list",
		func(p plane.Project) (string, []string) { return p.ID, []string{p.Identifier, p.Name} })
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

func (c *cache) user(ctx context.Context, key string) (plane.User, error) {
	if strings.EqualFold(key, "me") {
		return c.whoami(ctx)
	}
	if c.members == nil {
		members, err := c.client.Members(ctx)
		if err != nil {
			return plane.User{}, err
		}
		c.members = members
	}
	return find(c.members, key, "member", "workspace "+c.client.Workspace, "planectl user list",
		func(u plane.User) (string, []string) {
			return u.ID, []string{u.Email, u.DisplayName, fullName(u)}
		})
}

func (c *cache) state(ctx context.Context, p plane.Project, name string) (plane.State, error) {
	return findInProject(ctx, &c.states, c.client.States, p, name, "state",
		func(s plane.State) (string, string) { return s.ID, s.Name })
}

// stateInGroup returns the project's one state in a state group.
func (c *cache) stateInGroup(ctx context.Context, p plane.Project, group string) (plane.State, error) {
	group, err := checkStateGroup(group)
	if err != nil {
		return plane.State{}, err
	}
	states, err := c.states.get(ctx, p.ID, c.client.States)
	if err != nil {
		return plane.State{}, err
	}
	var match plane.State
	var names []string
	for _, s := range states {
		if s.Group == group {
			match = s
			names = append(names, s.Name)
		}
	}
	switch len(names) {
	case 1:
		return match, nil
	case 0:
		return match, notFoundf("project %s has no state in group %s", p.Identifier, group)
	default:
		return match, usagef("project %s has %d states in group %s: %s; pick one with --state",
			p.Identifier, len(names), group, strings.Join(names, ", "))
	}
}

func (c *cache) label(ctx context.Context, p plane.Project, name string) (plane.Label, error) {
	return findInProject(ctx, &c.labels, c.client.Labels, p, name, "label",
		func(l plane.Label) (string, string) { return l.ID, l.Name })
}

func (c *cache) cycleID(ctx context.Context, p plane.Project, name string) (string, error) {
	cy, err := findInProject(ctx, &c.cycles, c.client.Cycles, p, name, "cycle",
		func(cy plane.Cycle) (string, string) { return cy.ID, cy.Name })
	return cy.ID, err
}

func (c *cache) moduleID(ctx context.Context, p plane.Project, name string) (string, error) {
	m, err := findInProject(ctx, &c.modules, c.client.Modules, p, name, "module",
		func(m plane.Module) (string, string) { return m.ID, m.Name })
	return m.ID, err
}

func (c *cache) archivedCycleID(ctx context.Context, p plane.Project, name string) (string, error) {
	cy, err := findInProject(ctx, &c.archivedCycles, c.client.ArchivedCycles, p, name, "archived cycle",
		func(cy plane.Cycle) (string, string) { return cy.ID, cy.Name })
	return cy.ID, err
}

func (c *cache) archivedModuleID(ctx context.Context, p plane.Project, name string) (string, error) {
	m, err := findInProject(ctx, &c.archivedModules, c.client.ArchivedModules, p, name, "archived module",
		func(m plane.Module) (string, string) { return m.ID, m.Name })
	return m.ID, err
}
