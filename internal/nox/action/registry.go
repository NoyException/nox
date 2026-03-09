package action

import (
	"fmt"
	"sort"
	"sync"
)

type Registry struct {
	mu    sync.RWMutex
	specs map[ActionKind]Spec
}

func NewRegistry() *Registry {
	return &Registry{specs: map[ActionKind]Spec{}}
}

func (r *Registry) Register(spec Spec) error {
	if spec.Kind == "" {
		return fmt.Errorf("action kind is empty")
	}
	if spec.Class == "" {
		return fmt.Errorf("action %q class is empty", spec.Kind)
	}
	if spec.Lifecycle == "" {
		return fmt.Errorf("action %q lifecycle is empty", spec.Kind)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.specs[spec.Kind]; exists {
		return fmt.Errorf("action %q already registered", spec.Kind)
	}
	r.specs[spec.Kind] = spec
	return nil
}

func (r *Registry) MustRegister(spec Spec) {
	if err := r.Register(spec); err != nil {
		panic(err)
	}
}

func (r *Registry) Get(kind ActionKind) (Spec, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	spec, ok := r.specs[kind]
	return spec, ok
}

func (r *Registry) List() []Spec {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Spec, 0, len(r.specs))
	for _, spec := range r.specs {
		out = append(out, spec)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Kind < out[j].Kind })
	return out
}

func NewDefaultRegistry() *Registry {
	r := NewRegistry()
	r.MustRegister(Spec{Kind: KindFinish, Class: ClassRuntime, Lifecycle: LifecycleInstant, Description: "mark the current task finished"})
	r.MustRegister(Spec{Kind: KindPatch, Class: ClassRuntime, Lifecycle: LifecycleInstant, Description: "patch a task in the task graph"})
	r.MustRegister(Spec{Kind: KindAddChild, Class: ClassRuntime, Lifecycle: LifecycleInstant, Description: "create a child task"})
	r.MustRegister(Spec{Kind: KindSay, Class: ClassRuntime, Lifecycle: LifecycleInstant, Description: "send a SAY message to a child task"})
	r.MustRegister(Spec{Kind: KindStop, Class: ClassRuntime, Lifecycle: LifecycleInstant, Description: "gracefully stop an agent"})
	r.MustRegister(Spec{Kind: KindKill, Class: ClassRuntime, Lifecycle: LifecycleInstant, Description: "force kill an agent"})
	r.MustRegister(Spec{Kind: KindFilesystem, Class: ClassTool, Lifecycle: LifecycleDetached, Description: "start a detached filesystem action"})
	r.MustRegister(Spec{Kind: KindTerminal, Class: ClassTool, Lifecycle: LifecycleDetached, Description: "start a detached terminal action"})
	return r
}
