package split

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// stateFile is the part of a state (format 4) a split reads and writes.
type stateFile struct {
	Version          int                        `json:"version"`
	TerraformVersion string                     `json:"terraform_version"`
	Serial           int                        `json:"serial"`
	Lineage          string                     `json:"lineage"`
	Outputs          map[string]json.RawMessage `json:"outputs"`
	Resources        []stateResource            `json:"resources"`
	CheckResults     json.RawMessage            `json:"check_results"`
}

type stateResource struct {
	Module    string          `json:"module,omitempty"`
	Mode      string          `json:"mode"`
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	Provider  string          `json:"provider"`
	Instances []stateInstance `json:"instances"`
}

type stateInstance struct {
	IndexKey            any             `json:"index_key,omitempty"`
	Attributes          map[string]any  `json:"attributes"`
	Identity            map[string]any  `json:"identity,omitempty"`
	SensitiveAttributes json.RawMessage `json:"sensitive_attributes,omitempty"`
}

// sensitiveNames returns the top-level attributes an instance's
// sensitive_attributes name.
func (inst stateInstance) sensitiveNames() []string {
	var paths [][]struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(inst.SensitiveAttributes, &paths) != nil {
		return nil
	}
	var out []string
	for _, p := range paths {
		if len(p) > 0 && p[0].Type == "get_attr" {
			var name string
			if json.Unmarshal(p[0].Value, &name) == nil {
				out = append(out, name)
			}
		}
	}
	return out
}

// readState reads a state file and keeps each instance's full JSON, so a
// state written back loses nothing.
func readState(path string) (*stateFile, []json.RawMessage, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var s stateFile
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, nil, fmt.Errorf("%s is not a Terraform state: %w", filepath.Base(path), err)
	}
	if s.Version != 4 {
		return nil, nil, fmt.Errorf("%s has state format %d; splits read format 4", filepath.Base(path), s.Version)
	}
	var raw struct {
		Resources []json.RawMessage `json:"resources"`
	}
	_ = json.Unmarshal(data, &raw)
	return &s, raw.Resources, nil
}

// movedResource reports whether a state resource belongs to a moved
// resource or module call.
func movedResource(r stateResource, moved map[string]bool) bool {
	if r.Mode != "managed" && r.Mode != "data" {
		return false
	}
	if r.Module == "" {
		return r.Mode == "managed" && moved[r.Type+"."+r.Name]
	}
	// module.net or module.net["a"] or module.net[0], and what they call.
	first := r.Module
	if i := strings.Index(first, ".module."); i >= 0 {
		first = first[:i]
	}
	if i := strings.IndexByte(first, '['); i >= 0 {
		first = first[:i]
	}
	return moved[first]
}

// instanceAddress is the address of one instance.
func instanceAddress(r stateResource, inst stateInstance) string {
	addr := r.Type + "." + r.Name
	if r.Module != "" {
		addr = r.Module + "." + addr
	}
	switch k := inst.IndexKey.(type) {
	case float64:
		addr += "[" + strconv.FormatFloat(k, 'f', -1, 64) + "]"
	case string:
		addr += "[" + quote(k) + "]"
	}
	return addr
}

// loadImports reads the instances of the moved objects from the state and
// writes an import block for each: by resource identity where the
// provider records one (Terraform 1.12 and later), else by ID.
func (p *Plan) loadImports(o Options, m *module, moved map[string]bool) error {
	path := o.State
	if path == "" {
		local := filepath.Join(m.dir, "terraform.tfstate")
		if _, err := os.Stat(local); err != nil {
			return fmt.Errorf("no state to read the moved objects from: the import blocks need their instances and IDs. " +
				"Pull the state (terraform state pull > state.json) and pass it with --state")
		}
		path = local
	}
	s, _, err := readState(path)
	if err != nil {
		return err
	}
	p.StateFile = path
	p.sensitive = map[string]map[string]bool{}
	for _, r := range s.Resources {
		if r.Mode != "managed" || r.Module != "" {
			continue
		}
		for _, inst := range r.Instances {
			for _, name := range inst.sensitiveNames() {
				addr := r.Type + "." + r.Name
				if p.sensitive[addr] == nil {
					p.sensitive[addr] = map[string]bool{}
				}
				p.sensitive[addr][name] = true
			}
		}
	}
	byID := 0
	for _, r := range s.Resources {
		if r.Mode != "managed" || !movedResource(r, moved) {
			continue
		}
		for _, inst := range r.Instances {
			imp := Import{To: instanceAddress(r, inst)}
			if len(inst.Identity) > 0 {
				imp.Identity = inst.Identity
			} else if id, ok := inst.Attributes["id"].(string); ok && id != "" {
				imp.ID = id
				byID++
			} else {
				p.Problems = append(p.Problems, fmt.Sprintf("%s has no ID and no identity in the state, so no import block can adopt it", imp.To))
				continue
			}
			p.Imports = append(p.Imports, imp)
		}
	}
	sort.Slice(p.Imports, func(i, j int) bool { return p.Imports[i].To < p.Imports[j].To })
	if byID > 0 {
		p.Notes = append(p.Notes, fmt.Sprintf("%d import block(s) use the id attribute, since the provider recorded no identity for them: "+
			"check each against the import section of the resource's documentation (tf_docs), where some types want another format", byID))
	}
	if len(p.Imports) == 0 {
		p.Notes = append(p.Notes, "the state has no instance of the moved objects: nothing to import")
	}
	return nil
}

// splitStates writes two states from one: what stays, and what moves with
// a new lineage. Outputs of moved outputs go to the new one.
func splitStates(path string, moved map[string]bool, movedOutputs []string, oldOut, newOut string) error {
	s, raws, err := readState(path)
	if err != nil {
		return err
	}
	var keep, move []json.RawMessage
	for i, r := range s.Resources {
		if movedResource(r, moved) {
			move = append(move, raws[i])
		} else {
			keep = append(keep, raws[i])
		}
	}
	outKeep, outMove := map[string]json.RawMessage{}, map[string]json.RawMessage{}
	for name, v := range s.Outputs {
		if contains(movedOutputs, "output."+name) {
			outMove[name] = v
		} else {
			outKeep[name] = v
		}
	}
	write := func(path string, lineage string, resources []json.RawMessage, outputs map[string]json.RawMessage) error {
		doc := map[string]any{
			"version": 4, "terraform_version": s.TerraformVersion, "serial": s.Serial + 1, "lineage": lineage,
			"outputs": outputs, "resources": resources, "check_results": nil,
		}
		if resources == nil {
			doc["resources"] = []any{}
		}
		data, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		return os.WriteFile(path, data, 0o600)
	}
	if err := write(oldOut, s.Lineage, keep, outKeep); err != nil {
		return err
	}
	return write(newOut, s.Lineage+"-split", move, outMove)
}
