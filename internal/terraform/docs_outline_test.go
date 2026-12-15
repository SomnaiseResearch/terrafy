package terraform

import (
	"strings"
	"testing"
)

const sampleDoc = "# google_container_cluster\n\nManages a cluster.\n\n## Example Usage\n\n```hcl\nresource \"google_container_cluster\" \"primary\" {\n  name = \"c\"\n}\n```\n\n## Argument Reference\n\n* `name` - (Required) The name.\n\n* `location` - (Optional) The location.\n\n* `node_config` - (Optional) Parameters for nodes. Structure is documented below.\n\nThe `node_config` block supports:\n\n* `machine_type` - (Optional) The machine type.\n\n## Attributes Reference\n\n* `endpoint` - The IP address.\n"

func TestDocOutline(t *testing.T) {
	out := DocOutline(sampleDoc, 1000)
	for _, want := range []string{"Arguments: name, location, node_config, machine_type", "Example usage:", "## Argument Reference"} {
		if !strings.Contains(out, want) {
			t.Errorf("outline lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "endpoint") && strings.Contains(out, "Arguments: name, location, node_config, machine_type, endpoint") {
		t.Error("attributes listed as arguments")
	}
}

func TestDocOutlineBlockStyles(t *testing.T) {
	doc := "## Argument Reference\n\n* `name` - x\n\n<a name=\"nested_private_cluster_config\"></a>The `private_cluster_config` block supports:\n\nA `default_node_pool` block supports the following:\n"
	if out := DocOutline(doc, 100); !strings.Contains(out, "Blocks: private_cluster_config, default_node_pool") {
		t.Fatalf("block styles of the google and azurerm docs not found:\n%s", out)
	}
}

func TestDocMatches(t *testing.T) {
	out := DocMatches(sampleDoc, "MACHINE_TYPE", 1, 1)
	if !strings.Contains(out, "machine_type") || strings.Contains(out, "Manages a cluster") {
		t.Fatalf("matches:\n%s", out)
	}
	if DocMatches(sampleDoc, "nothing-like-this", 2, 2) != "" {
		t.Error("a missing text matched")
	}
}
