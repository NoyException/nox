package session

import (
	"fmt"
	"slices"
)

// Graph combines a semantic Session Tree (parent/children) and an execution-dependency DAG (Deps).
//
// The DAG must remain acyclic. Any patch introducing cycles must be rejected.
type Graph struct {
	Sessions map[ID]*Session
}

func NewGraph() *Graph {
	return &Graph{Sessions: map[ID]*Session{}}
}

func (g *Graph) Get(id ID) (*Session, bool) {
	t, ok := g.Sessions[id]
	return t, ok
}

func (g *Graph) Add(t *Session) error {
	if t == nil {
		return fmt.Errorf("session is nil")
	}
	if t.ID == 0 {
		return fmt.Errorf("session id is 0")
	}
	if _, exists := g.Sessions[t.ID]; exists {
		return fmt.Errorf("session %d already exists", t.ID)
	}
	cp := *t
	g.Sessions[t.ID] = &cp
	if err := g.ValidateAcyclic(); err != nil {
		delete(g.Sessions, t.ID)
		return err
	}
	return nil
}

type Patch struct {
	Summary     *string   `json:"summary,omitempty"`
	Acceptance  *string   `json:"acceptance,omitempty"`
	Priority    *Priority `json:"priority,omitempty"`
	Deps        *[]ID     `json:"deps,omitempty"`
	Scope       *Scope    `json:"scope,omitempty"`
	Splittable  *bool     `json:"splittable,omitempty"`
	AppendNotes []string  `json:"append_notes,omitempty"`
}

func (g *Graph) PatchSession(id ID, p Patch) error {
	t, ok := g.Sessions[id]
	if !ok {
		return fmt.Errorf("unknown session %d", id)
	}
	before := *t

	if p.Summary != nil {
		t.Summary = *p.Summary
	}
	if p.Acceptance != nil {
		t.Acceptance = *p.Acceptance
	}
	if p.Priority != nil {
		t.Priority = *p.Priority
	}
	if p.Deps != nil {
		// replace deps
		deps := make([]ID, 0, len(*p.Deps))
		deps = append(deps, (*p.Deps)...)
		t.Deps = deps
	}
	if p.Scope != nil {
		sc := *p.Scope
		t.Scope = sc
	}
	if p.Splittable != nil {
		t.Splittable = *p.Splittable
	}
	if len(p.AppendNotes) > 0 {
		t.Notes = append(t.Notes, p.AppendNotes...)
	}

	if err := g.ValidateAcyclic(); err != nil {
		*t = before
		return err
	}
	return nil
}

// ValidateAcyclic checks the deps DAG for cycles.
func (g *Graph) ValidateAcyclic() error {
	const (
		white = 0
		gray  = 1
		black = 2
	)
	color := map[ID]int{}
	var visit func(ID) error
	visit = func(id ID) error {
		s := color[id]
		if s == gray {
			return fmt.Errorf("deps cycle detected at session %d", id)
		}
		if s == black {
			return nil
		}
		color[id] = gray
		t, ok := g.Sessions[id]
		if ok {
			for _, dep := range t.Deps {
				if _, exists := g.Sessions[dep]; !exists {
					// Unknown deps are allowed at graph-level; readiness checks will handle it.
					continue
				}
				if err := visit(dep); err != nil {
					return err
				}
			}
		}
		color[id] = black
		return nil
	}

	for id := range g.Sessions {
		if color[id] == white {
			if err := visit(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// DepsFinished returns true if all deps exist and are finished.
func (g *Graph) DepsFinished(t *Session) bool {
	if t == nil {
		return false
	}
	for _, depID := range t.Deps {
		dep, ok := g.Sessions[depID]
		if !ok {
			return false
		}
		if dep.Status != StatusFinished {
			return false
		}
	}
	return true
}

func (g *Graph) AddChild(parentID ID, child *Session) error {
	if g == nil {
		return fmt.Errorf("graph is nil")
	}
	parent, ok := g.Sessions[parentID]
	if !ok {
		return fmt.Errorf("unknown parent session %d", parentID)
	}
	if child == nil {
		return fmt.Errorf("child session is nil")
	}
	if child.Parent != nil && *child.Parent != parentID {
		return fmt.Errorf("child session %d parent mismatch", child.ID)
	}
	if _, exists := g.Sessions[child.ID]; exists {
		return fmt.Errorf("session %d already exists", child.ID)
	}
	cp := *child
	cp.Parent = &parentID
	if err := g.Add(&cp); err != nil {
		return err
	}
	if !slices.Contains(parent.Children, cp.ID) {
		parent.Children = append(parent.Children, cp.ID)
	}
	return nil
}

func (g *Graph) DeleteSession(id ID) error {
	return g.DeleteSessions([]ID{id})
}

func (g *Graph) DeleteSessions(ids []ID) error {
	if g == nil {
		return fmt.Errorf("graph is nil")
	}
	if len(ids) == 0 {
		return fmt.Errorf("no sessions to delete")
	}
	deleteSet := make(map[ID]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			return fmt.Errorf("session id is 0")
		}
		if _, ok := g.Sessions[id]; !ok {
			return fmt.Errorf("unknown session %d", id)
		}
		deleteSet[id] = struct{}{}
	}

	for id := range deleteSet {
		t := g.Sessions[id]
		if t == nil {
			return fmt.Errorf("unknown session %d", id)
		}
		for _, childID := range t.Children {
			if childID == 0 {
				continue
			}
			if _, ok := deleteSet[childID]; !ok {
				return fmt.Errorf("session %d still has child sessions; delete them first or allow recursive delete", id)
			}
		}
	}

	for otherID, other := range g.Sessions {
		if other == nil {
			continue
		}
		if _, deleting := deleteSet[otherID]; deleting {
			continue
		}
		for depID := range deleteSet {
			if slices.Contains(other.Deps, depID) {
				return fmt.Errorf("session %d is still depended on by session %d", depID, otherID)
			}
		}
	}

	for id := range deleteSet {
		t := g.Sessions[id]
		if t == nil || t.Parent == nil {
			continue
		}
		if _, deletingParent := deleteSet[*t.Parent]; deletingParent {
			continue
		}
		if parent, ok := g.Sessions[*t.Parent]; ok && parent != nil {
			parent.Children = slices.DeleteFunc(parent.Children, func(childID ID) bool {
				_, deletingChild := deleteSet[childID]
				return childID == 0 || deletingChild
			})
		}
	}

	for id := range deleteSet {
		delete(g.Sessions, id)
	}
	return nil
}

func (g *Graph) Clone() *Graph {
	out := NewGraph()
	if g == nil {
		return out
	}
	for id, t := range g.Sessions {
		if t == nil {
			continue
		}
		cp := *t
		cp.Scope.Paths = append([]string(nil), t.Scope.Paths...)
		cp.Deps = append([]ID(nil), t.Deps...)
		cp.Children = append([]ID(nil), t.Children...)
		cp.Notes = append([]string(nil), t.Notes...)
		if t.Parent != nil {
			pid := *t.Parent
			cp.Parent = &pid
		}
		out.Sessions[id] = &cp
	}
	return out
}
