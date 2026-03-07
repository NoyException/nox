package llmreply

import (
	"encoding/json"
	"fmt"
)

// MarshalAudit returns a stable JSON encoding for an action.
func MarshalAudit(act Action) (json.RawMessage, error) {
	if act.Kind == "" {
		return nil, fmt.Errorf("action kind is empty")
	}
	b, err := json.Marshal(act.Audit())
	if err != nil {
		return nil, err
	}
	return b, nil
}
