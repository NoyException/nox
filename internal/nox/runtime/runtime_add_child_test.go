package runtime_test

import (
	"context"
	"testing"

	"github.com/nox/internal/nox/action"
	"github.com/nox/internal/nox/agent"
	"github.com/nox/internal/nox/task"
)

func TestRuntime_CreateTask_DefaultSplittable(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = rt.Close() }()

	rootID, err := rt.CreateTask(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	root, ok := rt.TaskByID(rootID)
	if !ok {
		t.Fatalf("missing root task")
	}
	if !root.Splittable {
		t.Fatalf("root task should default to splittable")
	}

	childID, err := rt.CreateChildTask(ctx, rootID, "child", nil, false)
	if err != nil {
		t.Fatalf("CreateChildTask: %v", err)
	}
	child, ok := rt.TaskByID(childID)
	if !ok {
		t.Fatalf("missing child task")
	}
	if child.Splittable {
		t.Fatalf("child task should default to non-splittable when requested false")
	}
	if child.Parent == nil || *child.Parent != rootID {
		t.Fatalf("child parent = %#v", child.Parent)
	}
	root, ok = rt.TaskByID(rootID)
	if !ok {
		t.Fatalf("missing root task after child creation")
	}
	if len(root.Children) != 1 || root.Children[0] != childID {
		t.Fatalf("root children = %#v", root.Children)
	}
}

func TestRuntime_HandleAction_AddChildCreatesTreeChild(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = rt.Close() }()

	rootID, err := rt.CreateTask(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	depID, err := rt.CreateTask(ctx, "dep", nil)
	if err != nil {
		t.Fatalf("CreateTask dep: %v", err)
	}
	act := action.Action{
		Kind: action.KindAddChild,
		AddChild: &action.AddChildPayload{
			Summary:    "implement child task",
			Acceptance: "tests pass",
			Priority:   string(task.P1),
			Deps:       []uint64{uint64(depID)},
			Notes:      []string{"split from parent"},
		},
	}
	if err := rt.HandleAction(ctx, agent.AgentID(1), rootID, act); err != nil {
		t.Fatalf("handleAction: %v", err)
	}
	root, _ := rt.TaskByID(rootID)
	if len(root.Children) != 1 {
		t.Fatalf("expected one child, got %#v", root.Children)
	}
	child, ok := rt.TaskByID(root.Children[0])
	if !ok {
		t.Fatalf("child task missing")
	}
	if child.Parent == nil || *child.Parent != rootID {
		t.Fatalf("child parent = %#v", child.Parent)
	}
	if child.Acceptance != "tests pass" {
		t.Fatalf("acceptance = %q", child.Acceptance)
	}
	if child.Priority != task.P1 {
		t.Fatalf("priority = %q", child.Priority)
	}
	if len(child.Deps) != 1 || child.Deps[0] != depID {
		t.Fatalf("deps = %#v", child.Deps)
	}
	if len(child.Notes) != 1 || child.Notes[0] != "split from parent" {
		t.Fatalf("notes = %#v", child.Notes)
	}
	if child.Splittable {
		t.Fatalf("new child should default to non-splittable")
	}
}

func TestRuntime_CreateChildTask_RejectsNonSplittableParent(t *testing.T) {
	ctx := context.Background()
	rt, err := newRuntimeForTest("")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = rt.Close() }()

	rootID, err := rt.CreateTask(ctx, "root", nil)
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	f := false
	if err := rt.PatchTask(ctx, rootID, task.Patch{Splittable: &f}); err != nil {
		t.Fatalf("PatchTask: %v", err)
	}
	if _, err := rt.CreateChildTask(ctx, rootID, "child", nil, false); err == nil {
		t.Fatalf("expected non-splittable parent rejection")
	}
}
