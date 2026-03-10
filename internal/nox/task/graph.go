package task

import (
	"fmt"
	"slices"
)

// Graph combines a semantic Task Tree (parent/children) and an execution-dependency DAG (Deps).
//
// The DAG must remain acyclic. Any patch introducing cycles must be rejected.
type Graph struct {
	Tasks map[TaskID]*Task
}

func NewGraph() *Graph {
	return &Graph{Tasks: map[TaskID]*Task{}}
}

func (g *Graph) Get(id TaskID) (*Task, bool) {
	t, ok := g.Tasks[id]
	return t, ok
}

func (g *Graph) Add(t *Task) error {
	if t == nil {
		return fmt.Errorf("task is nil")
	}
	if t.ID == 0 {
		return fmt.Errorf("task id is 0")
	}
	if _, exists := g.Tasks[t.ID]; exists {
		return fmt.Errorf("task %d already exists", t.ID)
	}
	cp := *t
	g.Tasks[t.ID] = &cp
	if err := g.ValidateAcyclic(); err != nil {
		delete(g.Tasks, t.ID)
		return err
	}
	return nil
}

type Patch struct {
	Summary     *string   `json:"summary,omitempty"`
	Acceptance  *string   `json:"acceptance,omitempty"`
	Priority    *Priority `json:"priority,omitempty"`
	Deps        *[]TaskID `json:"deps,omitempty"`
	Scope       *Scope    `json:"scope,omitempty"`
	Splittable  *bool     `json:"splittable,omitempty"`
	AppendNotes []string  `json:"append_notes,omitempty"`
}

func (g *Graph) PatchTask(id TaskID, p Patch) error {
	t, ok := g.Tasks[id]
	if !ok {
		return fmt.Errorf("unknown task %d", id)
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
		deps := make([]TaskID, 0, len(*p.Deps))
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
	color := map[TaskID]int{}
	var visit func(TaskID) error
	visit = func(id TaskID) error {
		s := color[id]
		if s == gray {
			return fmt.Errorf("deps cycle detected at task %d", id)
		}
		if s == black {
			return nil
		}
		color[id] = gray
		t, ok := g.Tasks[id]
		if ok {
			for _, dep := range t.Deps {
				if _, exists := g.Tasks[dep]; !exists {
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

	for id := range g.Tasks {
		if color[id] == white {
			if err := visit(id); err != nil {
				return err
			}
		}
	}
	return nil
}

// DepsFinished returns true if all deps exist and are finished.
func (g *Graph) DepsFinished(t *Task) bool {
	if t == nil {
		return false
	}
	for _, depID := range t.Deps {
		dep, ok := g.Tasks[depID]
		if !ok {
			return false
		}
		if dep.Status != StatusFinished {
			return false
		}
	}
	return true
}

func (g *Graph) AddChild(parentID TaskID, child *Task) error {
	if g == nil {
		return fmt.Errorf("graph is nil")
	}
	parent, ok := g.Tasks[parentID]
	if !ok {
		return fmt.Errorf("unknown parent task %d", parentID)
	}
	if child == nil {
		return fmt.Errorf("child task is nil")
	}
	if child.Parent != nil && *child.Parent != parentID {
		return fmt.Errorf("child task %d parent mismatch", child.ID)
	}
	if _, exists := g.Tasks[child.ID]; exists {
		return fmt.Errorf("task %d already exists", child.ID)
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

func (g *Graph) DeleteTask(id TaskID) error {
	if g == nil {
		return fmt.Errorf("graph is nil")
	}
	t, ok := g.Tasks[id]
	if !ok {
		return fmt.Errorf("unknown task %d", id)
	}
	if len(t.Children) > 0 {
		return fmt.Errorf("task %d still has child tasks", id)
	}
	for otherID, other := range g.Tasks {
		if otherID == id || other == nil {
			continue
		}
		if slices.Contains(other.Deps, id) {
			return fmt.Errorf("task %d is still depended on by task %d", id, otherID)
		}
	}
	if t.Parent != nil {
		if parent, ok := g.Tasks[*t.Parent]; ok && parent != nil {
			parent.Children = slices.DeleteFunc(parent.Children, func(childID TaskID) bool { return childID == id || childID == 0 })
		}
	}
	delete(g.Tasks, id)
	return nil
}

func (g *Graph) Clone() *Graph {
	out := NewGraph()
	if g == nil {
		return out
	}
	for id, t := range g.Tasks {
		if t == nil {
			continue
		}
		cp := *t
		cp.Scope.Paths = append([]string(nil), t.Scope.Paths...)
		cp.Deps = append([]TaskID(nil), t.Deps...)
		cp.Children = append([]TaskID(nil), t.Children...)
		cp.Notes = append([]string(nil), t.Notes...)
		if t.Parent != nil {
			pid := *t.Parent
			cp.Parent = &pid
		}
		out.Tasks[id] = &cp
	}
	return out
}
