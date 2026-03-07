package llmreply

import (
	"encoding/json"
	"fmt"
)

// Auditable is implemented by executable actions that can provide a stable,
// JSON-serializable representation for replay/audit.
//
// The returned value must be JSON-safe.
type Auditable interface {
	Action
	Audit() any
}

// MarshalAudit returns a stable JSON encoding for an action.
//
// If the action implements Auditable, its Audit() output is used.
// Otherwise, we best-effort marshal the concrete struct.
func MarshalAudit(act Action) (json.RawMessage, error) {
	if act == nil {
		return nil, fmt.Errorf("action is nil")
	}
	if a, ok := act.(Auditable); ok {
		b, err := json.Marshal(a.Audit())
		if err != nil {
			return nil, err
		}
		return b, nil
	}
	b, err := json.Marshal(act)
	if err != nil {
		return nil, err
	}
	return b, nil
}
