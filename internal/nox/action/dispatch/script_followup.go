package dispatch

import (
	"context"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/action/protocol"
	"go.starlark.net/starlark"
)

type scriptFollowUpQueue struct {
	items []scriptFollowUpItem
}

type scriptFollowUpItem struct {
	build func() action.Action
}

func (q *scriptFollowUpQueue) enqueueAction(act action.Action) {
	q.enqueueBuilder(func() action.Action { return act })
}

func (q *scriptFollowUpQueue) enqueueBuilder(build func() action.Action) {
	if build == nil {
		return
	}
	q.items = append(q.items, scriptFollowUpItem{build: build})
}

func (q *scriptFollowUpQueue) dispatchAll(ctx context.Context, engine *DefaultEngine, inv protocol.Invocation) error {
	for _, item := range q.items {
		if item.build == nil {
			continue
		}
		if err := engine.Dispatch(ctx, inv.AgentID, inv.TaskID, item.build(), nil); err != nil {
			return err
		}
	}
	return nil
}

func (s *scriptExecutor) commitPending() error {
	return s.followUps.dispatchAll(s.ctx, s.engine, s.inv)
}

func (s *scriptExecutor) dispatchAction(act action.Action) (starlark.Value, error) {
	s.followUps.enqueueAction(act)
	return starlark.None, nil
}

func (s *scriptExecutor) queueFilesystemAction(fnName, method string, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var filePath string
	var startLine, lineCount int
	if err := starlark.UnpackArgs(fnName, args, kwargs, "path", &filePath, "start_line", &startLine, "line_count", &lineCount); err != nil {
		return nil, err
	}
	if method == "" {
		method = "pin"
	}
	return s.dispatchAction(action.NewFilesystemAction(action.FilesystemPayload{
		Method:    method,
		Path:      filePath,
		StartLine: startLine,
		LineCount: lineCount,
	}))
}

func (s *scriptExecutor) queueCodeAction(payload action.CodeWritePayload) (starlark.Value, error) {
	return s.dispatchAction(action.NewCodeWriteAction(payload))
}
