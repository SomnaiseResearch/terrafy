package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestAskSeveralQuestions(t *testing.T) {
	input := json.RawMessage(`{"questions":[
{"question":"Compute?","options":["Lambda","ECS Fargate"],"default":"Lambda"},
{"question":"Region?","options":["eu-central-1","us-east-1"],"default":"eu-central-1"},
{"question":"Budget per month?"}]}`)

	// No user: the defaults stand.
	res := AskTool{}.Run(context.Background(), &Env{}, input)
	if res.IsError || !strings.Contains(res.Content, "- Compute?: Lambda") || !strings.Contains(res.Content, "- Region?: eu-central-1") ||
		!strings.Contains(res.Content, "questions without a default") {
		t.Fatalf("headless: %+v", res)
	}

	// A user who takes the first option each time.
	var asked []Question
	env := &Env{Ask: func(ctx context.Context, q Question) (string, error) {
		asked = append(asked, q)
		if len(q.Options) == 0 {
			return "500 USD", nil
		}
		return q.Options[0], nil
	}}
	res = AskTool{}.Run(context.Background(), env, input)
	if res.IsError || res.Content != "The user answered:\n- Compute?: Lambda\n- Region?: eu-central-1\n- Budget per month?: 500 USD" {
		t.Fatalf("answers: %q", res.Content)
	}
	if len(asked) != 3 || asked[0].Text != "(1/3) Compute?" || asked[0].Options[0] != "Lambda (recommended)" || asked[0].Options[1] != "ECS Fargate" {
		t.Fatalf("asked: %+v", asked)
	}

	// One question as before.
	res = AskTool{}.Run(context.Background(), env, json.RawMessage(`{"question":"Name?","options":["a","b"]}`))
	if res.Content != "The user answered: a" {
		t.Fatalf("single: %q", res.Content)
	}
}
