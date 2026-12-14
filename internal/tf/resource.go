package tf

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"strings"

	"github.com/SomnaiseResearch/terra/internal/project"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	ctyjson "github.com/zclconf/go-cty/cty/json"
)

// NewResource serializes literal JSON values. Interpolation-like strings are
// escaped by HCL. References and nested blocks need a deliberate source edit.
func NewResource(p *project.Project, path, typ, label, attrs string) (project.Change, error) {
	var zero project.Change
	if !strings.HasSuffix(path, ".tf") || !hclsyntax.ValidIdentifier(typ) || !hclsyntax.ValidIdentifier(label) {
		return zero, errors.New("use a .tf path and valid resource type and label")
	}
	var args map[string]ctyjson.SimpleJSONValue
	if json.Unmarshal([]byte(attrs), &args) != nil || args == nil {
		return zero, errors.New("attributes must be an object of literal JSON values")
	}
	file := hclwrite.NewEmptyFile()
	body := file.Body().AppendNewBlock("resource", []string{typ, label}).Body()
	for _, key := range slices.Sorted(maps.Keys(args)) {
		if !hclsyntax.ValidIdentifier(key) {
			return zero, fmt.Errorf("invalid argument name %q", key)
		}
		body.SetAttributeValue(key, args[key].Value)
	}
	old, err := p.Read(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return zero, err
	}
	next := string(file.Bytes())
	if len(old) > 0 {
		next = strings.TrimRight(string(old), "\n") + "\n\n" + next
	}
	return p.Propose(path, string(old), next)
}
