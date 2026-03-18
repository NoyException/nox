package action

import (
	"fmt"
	"sort"
	"sync"
	"time"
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
	if spec.ExecutionMode == "" {
		return fmt.Errorf("action %q execution mode is empty", spec.Kind)
	}
	if spec.ExecutionMode == ExecutionGraceAsync && spec.ExecutionGrace <= 0 {
		return fmt.Errorf("action %q execution grace must be > 0 for grace_async", spec.Kind)
	}
	if spec.Visibility == "" {
		return fmt.Errorf("action %q visibility is empty", spec.Kind)
	}
	if spec.ClosePolicy == "" {
		return fmt.Errorf("action %q close policy is empty", spec.Kind)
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
	r.MustRegister(Spec{Kind: KindScript, Class: ClassRuntime, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "execute a starlark script through the dispatcher runtime"})
	r.MustRegister(Spec{Kind: KindTask, Class: ClassRuntime, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "add, patch, or delete a task in the task graph"})
	r.MustRegister(Spec{Kind: KindSay, Class: ClassRuntime, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "send a SAY message to a child task"})
	r.MustRegister(Spec{Kind: KindStop, Class: ClassRuntime, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "gracefully stop an agent"})
	r.MustRegister(Spec{Kind: KindKill, Class: ClassRuntime, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "force kill an agent"})
	r.MustRegister(Spec{Kind: KindDurable, Class: ClassRuntime, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "submit typed durable semantic state updates"})
	r.MustRegister(Spec{Kind: KindApplyPatch, Class: ClassTool, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "apply a workspace patch"})
	r.MustRegister(Spec{Kind: KindCodeWrite, Class: ClassTool, ExecutionMode: ExecutionInline, Visibility: VisibilityEphemeral, ClosePolicy: ClosePolicyManual, Description: "write one full text file through the dispatcher runtime"})
	r.MustRegister(Spec{Kind: KindFilesystem, Class: ClassTool, ExecutionMode: ExecutionGraceAsync, ExecutionGrace: 500 * time.Millisecond, Visibility: VisibilityAttached, ClosePolicy: ClosePolicyManual, Description: "start a tracked filesystem action with grace-before-attach"})
	r.MustRegister(Spec{Kind: KindTerminal, Class: ClassTool, ExecutionMode: ExecutionGraceAsync, ExecutionGrace: 5 * time.Second, Visibility: VisibilityAttached, ClosePolicy: ClosePolicyManual, Description: "start a tracked terminal action with grace-before-attach"})
	return r
}
