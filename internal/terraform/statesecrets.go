package terraform

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// StateSecret is a sensitive value a state file holds in plain text.
type StateSecret struct {
	// Address is the object (aws_db_instance.main) or the output
	// (output.db_password).
	Address string `json:"address"`
	// Path is the attribute inside it (password, master_user_secret[0].secret_arn).
	Path string `json:"path,omitempty"`
	// Fix says how to keep it out of the state, when the provider offers
	// a way.
	Fix string `json:"fix,omitempty"`
}

// StateSecrets lists the sensitive values a state file (format 4) holds:
// the attributes Terraform marked sensitive that have a value, and the
// outputs marked sensitive. The values themselves are never read out.
// loaded (may be nil) are provider schemas, for how to keep each one out:
// a write-only twin of the argument, or an ephemeral resource of the type.
func StateSecrets(path string, loaded map[string]Loaded) ([]StateSecret, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s struct {
		Version int `json:"version"`
		Outputs map[string]struct {
			Sensitive bool `json:"sensitive"`
			Value     any  `json:"value"`
		} `json:"outputs"`
		Resources []struct {
			Module    string `json:"module"`
			Mode      string `json:"mode"`
			Type      string `json:"type"`
			Name      string `json:"name"`
			Provider  string `json:"provider"`
			Instances []struct {
				IndexKey            any             `json:"index_key"`
				Attributes          map[string]any  `json:"attributes"`
				SensitiveAttributes json.RawMessage `json:"sensitive_attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s is not a Terraform state: %w", filepath.Base(path), err)
	}
	if s.Version != 4 {
		return nil, fmt.Errorf("%s has state format %d; this reads format 4", filepath.Base(path), s.Version)
	}
	var out []StateSecret
	for _, r := range s.Resources {
		addr := r.Type + "." + r.Name
		if r.Mode == "data" {
			addr = "data." + addr
		}
		if r.Module != "" {
			addr = r.Module + "." + addr
		}
		for _, inst := range r.Instances {
			a := addr
			switch k := inst.IndexKey.(type) {
			case float64:
				a += "[" + strconv.FormatFloat(k, 'f', -1, 64) + "]"
			case string:
				a += "[" + strconv.Quote(k) + "]"
			}
			for _, p := range sensitivePaths(inst.SensitiveAttributes) {
				if !hasValue(inst.Attributes, p) {
					continue
				}
				fix := secretFix(r.Mode, r.Type, p, loaded)
				if plainParameter(r.Type, inst.Attributes, p) {
					// The provider marks every parameter value sensitive;
					// a String parameter is kept unencrypted in SSM, so it
					// is most likely configuration, not a secret.
					fix = "a String parameter, which SSM keeps unencrypted: most likely no secret (the provider marks every value sensitive), so leave it unless it holds one; then make it a SecureString with value_wo"
				}
				out = append(out, StateSecret{Address: a, Path: pathText(p), Fix: fix})
			}
		}
	}
	for name, o := range s.Outputs {
		if o.Sensitive && o.Value != nil && o.Value != "" {
			out = append(out, StateSecret{Address: "output." + name,
				Fix: "root module outputs are stored in the state: read the value where it is needed instead of passing it through an output"})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Address != out[j].Address {
			return out[i].Address < out[j].Address
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// sensitivePaths reads sensitive_attributes: a list of paths, each a list
// of steps such as {"type": "get_attr", "value": "password"} or
// {"type": "index", "value": {"value": 0, "type": "number"}}.
func sensitivePaths(raw json.RawMessage) [][]any {
	if len(raw) == 0 {
		return nil
	}
	var paths [][]struct {
		Type  string          `json:"type"`
		Value json.RawMessage `json:"value"`
	}
	if json.Unmarshal(raw, &paths) != nil {
		return nil
	}
	var out [][]any
	for _, p := range paths {
		var steps []any
		for _, st := range p {
			switch st.Type {
			case "get_attr":
				var name string
				if json.Unmarshal(st.Value, &name) == nil {
					steps = append(steps, name)
				}
			case "index":
				var idx struct {
					Value any `json:"value"`
				}
				if json.Unmarshal(st.Value, &idx) == nil {
					steps = append(steps, idx.Value)
				}
			}
		}
		if len(steps) > 0 {
			out = append(out, steps)
		}
	}
	return out
}

// hasValue reports whether the attributes hold a value at the path that
// is not null or empty.
func hasValue(attrs map[string]any, path []any) bool {
	var cur any = attrs
	for _, step := range path {
		switch c := cur.(type) {
		case map[string]any:
			name, ok := step.(string)
			if !ok {
				return false
			}
			cur = c[name]
		case []any:
			f, ok := step.(float64)
			if !ok || int(f) < 0 || int(f) >= len(c) {
				return false
			}
			cur = c[int(f)]
		default:
			return false
		}
	}
	switch v := cur.(type) {
	case nil:
		return false
	case string:
		return v != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

func pathText(path []any) string {
	var b strings.Builder
	for i, step := range path {
		switch s := step.(type) {
		case string:
			if i > 0 {
				b.WriteByte('.')
			}
			b.WriteString(s)
		case float64:
			b.WriteString("[" + strconv.FormatFloat(s, 'f', -1, 64) + "]")
		default:
			fmt.Fprintf(&b, "[%v]", s)
		}
	}
	return b.String()
}

// secretFix says how a provider lets a value stay out of the state.
func secretFix(mode, typ string, path []any, loaded map[string]Loaded) string {
	top, _ := path[0].(string)
	for _, l := range loaded {
		if l.Schema == nil {
			continue
		}
		if mode == "managed" {
			if sch := l.Schema.ResourceSchemas[typ]; sch != nil && sch.Block != nil {
				if twin := sch.Block.Attributes[top+"_wo"]; twin != nil && twin.WriteOnly {
					fix := fmt.Sprintf("use the write-only argument %s_wo, which Terraform never stores (Terraform 1.11 or later; tf_write_only rewrites it)", top)
					if sch.Block.Attributes[top+"_wo_version"] != nil {
						fix += fmt.Sprintf(", with %s_wo_version to change it", top)
					}
					return fix
				}
				if _, ok := l.Schema.EphemeralResourceSchemas[typ]; ok && generatesSecret(sch) {
					return fmt.Sprintf("generate it with ephemeral %q, which is never stored (Terraform 1.10 or later)", typ)
				}
			}
		}
		if mode == "data" {
			if _, ok := l.Schema.EphemeralResourceSchemas[typ]; ok {
				return fmt.Sprintf("read it with ephemeral %q, which is never stored (Terraform 1.10 or later)", typ)
			}
		}
	}
	return ""
}

// plainParameter reports whether a path is the value of an SSM parameter
// of type String or StringList.
func plainParameter(typ string, attrs map[string]any, path []any) bool {
	if typ != "aws_ssm_parameter" || len(path) != 1 || path[0] != "value" {
		return false
	}
	t, _ := attrs["type"].(string)
	return t == "String" || t == "StringList"
}
