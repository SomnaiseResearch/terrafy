package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// Todo is one task in the agent's plan.
type Todo struct {
	Content string `json:"content"`
	Status  string `json:"status"` // pending, in_progress, completed
}

// TodoList is the shared, mutable task list of a session.
type TodoList struct {
	mu    sync.Mutex
	items []Todo
}

// Set replaces the list.
func (l *TodoList) Set(items []Todo) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.items = append([]Todo(nil), items...)
}

// Items returns a copy of the list.
func (l *TodoList) Items() []Todo {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]Todo(nil), l.items...)
}

// TodoTool lets the model maintain a visible task list.
type TodoTool struct{}

func (TodoTool) Name() string { return "todo_write" }
func (TodoTool) Description() string {
	return "Create or update the task list for the current request. Use it for work with three or more steps: " +
		"list the steps, keep exactly one in_progress, and mark each completed as soon as it is done. " +
		"Send the complete list every time."
}
func (TodoTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{
"todos":{"type":"array","items":{"type":"object","properties":{
 "content":{"type":"string","description":"The task, imperative"},
 "status":{"type":"string","enum":["pending","in_progress","completed"]}},
 "required":["content","status"],"additionalProperties":false}}},
"required":["todos"],"additionalProperties":false}`)
}
func (TodoTool) Kind() Kind         { return KindMeta }
func (TodoTool) ParallelSafe() bool { return false }

type todoInput struct {
	Todos []Todo `json:"todos"`
}

// TodoDisplay is the UI payload of the todo list.
type TodoDisplay struct{ Items []Todo }

func (TodoTool) Describe(env *Env, input json.RawMessage) (Action, error) {
	return Action{Tool: "todo_write", Kind: KindMeta, Risk: RiskSafe, Summary: "Update tasks"}, nil
}

func (TodoTool) Run(ctx context.Context, env *Env, input json.RawMessage) *Result {
	var in todoInput
	if err := Decode(input, &in); err != nil {
		return Errorf("%v", err)
	}
	inProgress := 0
	for _, t := range in.Todos {
		switch t.Status {
		case "pending", "completed":
		case "in_progress":
			inProgress++
		default:
			return Errorf("invalid status %q for %q", t.Status, t.Content)
		}
	}
	env.Todos.Set(in.Todos)
	done := 0
	var b strings.Builder
	for _, t := range in.Todos {
		if t.Status == "completed" {
			done++
		}
	}
	fmt.Fprintf(&b, "Task list updated: %d of %d completed.", done, len(in.Todos))
	if inProgress > 1 {
		b.WriteString(" Note: keep only one task in_progress at a time.")
	}
	return &Result{Content: b.String(), Summary: fmt.Sprintf("%d/%d tasks done", done, len(in.Todos)), Display: &TodoDisplay{Items: in.Todos}}
}
