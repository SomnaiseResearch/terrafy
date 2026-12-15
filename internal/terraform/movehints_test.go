package terraform

import (
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
)

func TestMoveHintsPairByValues(t *testing.T) {
	del := func(addr, name string) *tfjson.ResourceChange {
		return &tfjson.ResourceChange{Address: addr, Type: "aws_sqs_queue", ActionReason: tfjson.ActionReasonDeleteBecauseWrongRepetition,
			Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionDelete}, Before: map[string]any{"name": name, "id": "https://q/" + name}}}
	}
	cre := func(addr, name string) *tfjson.ResourceChange {
		return &tfjson.ResourceChange{Address: addr, Type: "aws_sqs_queue",
			Change: &tfjson.Change{Actions: tfjson.Actions{tfjson.ActionCreate}, After: map[string]any{"name": name}}}
	}
	hints := moveHints(
		[]*tfjson.ResourceChange{del("aws_sqs_queue.worker[0]", "atlas-ingest"), del("aws_sqs_queue.worker[1]", "atlas-resize")},
		[]*tfjson.ResourceChange{cre(`aws_sqs_queue.worker["resize"]`, "atlas-resize"), cre(`aws_sqs_queue.worker["ingest"]`, "atlas-ingest")},
	)
	got := strings.Join(hints, "\n")
	for _, want := range []string{
		"from = aws_sqs_queue.worker[0]\n  to   = aws_sqs_queue.worker[\"ingest\"]",
		"from = aws_sqs_queue.worker[1]\n  to   = aws_sqs_queue.worker[\"resize\"]",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing hint %q in:\n%s", want, got)
		}
	}
	if len(hints) != 2 {
		t.Errorf("each create is used once, got %d hints", len(hints))
	}
}
