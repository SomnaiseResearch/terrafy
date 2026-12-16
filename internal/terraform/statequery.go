package terraform

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"
)

// QueryOptions select the objects of a state.
type QueryOptions struct {
	// Type is a resource type or a glob (aws_security_group*); empty is all.
	Type string
	// Address is an address glob (module.network.*); empty is all.
	Address string
	// Attributes are the attributes to show, as paths (tags.Name,
	// ingress); empty shows every top-level attribute.
	Attributes []string
	// Contains keeps objects with an attribute value that contains this
	// text (0.0.0.0/0); empty keeps all.
	Contains string
	// Data includes data sources.
	Data bool
}

// QueryHit is one object of a state.
type QueryHit struct {
	Address    string         `json:"address"`
	Type       string         `json:"type"`
	Attributes map[string]any `json:"attributes"`
	// Matched names the attributes whose value contains the text.
	Matched []string `json:"matched,omitempty"`
}

// masked stands in for a value the state marks sensitive.
const masked = "(sensitive)"

// stateObject is one resource instance of a state.
type stateObject struct {
	Address          string
	Mode, Type, Name string
	Attributes       map[string]any
	Sensitive        [][]any
}

// readStateObjects reads the resource instances of a state file
// (format 4), sorted by address.
func readStateObjects(statePath string) ([]stateObject, error) {
	data, err := os.ReadFile(statePath)
	if err != nil {
		return nil, err
	}
	var s struct {
		Version   int `json:"version"`
		Resources []struct {
			Module    string `json:"module"`
			Mode      string `json:"mode"`
			Type      string `json:"type"`
			Name      string `json:"name"`
			Instances []struct {
				IndexKey            any             `json:"index_key"`
				Attributes          map[string]any  `json:"attributes"`
				SensitiveAttributes json.RawMessage `json:"sensitive_attributes"`
			} `json:"instances"`
		} `json:"resources"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("not a Terraform state: %w", err)
	}
	if s.Version != 4 {
		return nil, fmt.Errorf("state format %d; this reads format 4", s.Version)
	}
	var out []stateObject
	for _, r := range s.Resources {
		base := r.Type + "." + r.Name
		if r.Mode == "data" {
			base = "data." + base
		}
		if r.Module != "" {
			base = r.Module + "." + base
		}
		for _, inst := range r.Instances {
			addr := base
			switch k := inst.IndexKey.(type) {
			case float64:
				addr += "[" + strconv.FormatFloat(k, 'f', -1, 64) + "]"
			case string:
				addr += "[" + strconv.Quote(k) + "]"
			}
			out = append(out, stateObject{Address: addr, Mode: r.Mode, Type: r.Type, Name: r.Name, Attributes: inst.Attributes, Sensitive: sensitivePaths(inst.SensitiveAttributes)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out, nil
}

// secretKeys names the top-level attributes of an object that hold a
// secret: by the state's sensitive paths, the provider schema (loaded,
// may be nil), the known secret attributes of its type, or their names.
func secretKeys(o stateObject, loaded map[string]Loaded) map[string]bool {
	out := map[string]bool{}
	for _, p := range o.Sensitive {
		if len(p) > 0 {
			if top, ok := p[0].(string); ok {
				out[top] = true
			}
		}
	}
	for name := range schemaSensitive(loaded, o.Mode, o.Type) {
		out[name] = true
	}
	for k, v := range o.Attributes {
		if _, isBool := v.(bool); secretName(k) && !isBool {
			out[k] = true
		}
	}
	return out
}

// maskedAttributes copies an object's attributes with every secret
// masked, nested ones included.
func maskedAttributes(o stateObject, loaded map[string]Loaded) map[string]any {
	secret := secretKeys(o, loaded)
	attrs := map[string]any{}
	for k, v := range o.Attributes {
		if secret[k] && v != nil && !emptyValue(v) {
			attrs[k] = masked
			continue
		}
		attrs[k] = maskNamed(k, v)
	}
	return attrs
}

// QueryState reads a state file (format 4) and returns the objects that
// match, with the attributes asked for. Sensitive values are masked and
// never match Contains: the paths the state marks sensitive, attributes
// the provider schema (loaded, may be nil) marks sensitive, and
// attributes whose names say they hold a secret.
func QueryState(statePath string, o QueryOptions, loaded map[string]Loaded) ([]QueryHit, error) {
	objects, err := readStateObjects(statePath)
	if err != nil {
		return nil, err
	}
	var hits []QueryHit
	for _, obj := range objects {
		if obj.Mode == "data" && !o.Data {
			continue
		}
		if o.Type != "" {
			if ok, _ := path.Match(o.Type, obj.Type); !ok {
				continue
			}
		}
		if o.Address != "" && !addressMatches(o.Address, obj.Address) {
			continue
		}
		attrs := maskedAttributes(obj, loaded)
		hit := QueryHit{Address: obj.Address, Type: obj.Type, Attributes: map[string]any{}}
		if o.Contains != "" {
			for k, v := range attrs {
				if containsText(v, o.Contains) {
					hit.Matched = append(hit.Matched, k)
				}
			}
			if len(hit.Matched) == 0 {
				continue
			}
			sort.Strings(hit.Matched)
		}
		if len(o.Attributes) == 0 {
			for k, v := range attrs {
				if v != nil && !emptyValue(v) {
					hit.Attributes[k] = v
				}
			}
		} else {
			for _, p := range o.Attributes {
				if v, ok := lookup(attrs, p); ok {
					hit.Attributes[p] = v
				}
			}
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

// addressMatches says whether an address glob (module.network.*) or an
// address prefix (aws_instance.app for its instances, module.network for
// what the module holds) selects an object's address.
func addressMatches(pattern, addr string) bool {
	if ok, _ := path.Match(pattern, addr); ok || pattern == addr {
		return true
	}
	if p, glob := strings.CutSuffix(pattern, "*"); glob {
		return strings.HasPrefix(addr, p)
	}
	return strings.HasPrefix(addr, pattern+"[") || strings.HasPrefix(addr, pattern+".")
}

func containsText(v any, text string) bool {
	switch t := v.(type) {
	case string:
		return t != masked && strings.Contains(t, text)
	case []any:
		for _, e := range t {
			if containsText(e, text) {
				return true
			}
		}
	case map[string]any:
		for _, e := range t {
			if containsText(e, text) {
				return true
			}
		}
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64) == text
	case bool:
		return strconv.FormatBool(t) == text
	}
	return false
}

func emptyValue(v any) bool {
	switch t := v.(type) {
	case string:
		return t == ""
	case []any:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	}
	return false
}

// lookup reads a dotted path (tags.Name, ingress.0.cidr_blocks,
// ingress.*.from_port) from attributes; * maps over a list.
func lookup(attrs map[string]any, p string) (any, bool) {
	parts := strings.Split(p, ".")
	var walk func(v any, parts []string) (any, bool)
	walk = func(v any, parts []string) (any, bool) {
		if len(parts) == 0 {
			return v, true
		}
		switch t := v.(type) {
		case map[string]any:
			next, ok := t[parts[0]]
			if !ok {
				return nil, false
			}
			return walk(next, parts[1:])
		case []any:
			if parts[0] == "*" {
				var out []any
				for _, e := range t {
					if r, ok := walk(e, parts[1:]); ok {
						out = append(out, r)
					}
				}
				return out, true
			}
			i, err := strconv.Atoi(parts[0])
			if err != nil || i < 0 || i >= len(t) {
				return nil, false
			}
			return walk(t[i], parts[1:])
		case string:
			if t == masked {
				return masked, true
			}
		}
		return nil, false
	}
	return walk(attrs, parts)
}

// knownSecrets are attributes that hold secrets under names that do not
// say so, for when neither the state nor a cached schema marks them.
var knownSecrets = map[string][]string{
	"random_password":      {"result", "bcrypt_hash"},
	"kubernetes_secret":    {"data", "binary_data"},
	"kubernetes_secret_v1": {"data", "binary_data"},
	"vault_generic_secret": {"data", "data_json"},
	"vault_kv_secret_v2":   {"data", "data_json"},
	"vault_kv_secret":      {"data", "data_json"},
	"tls_private_key":      {"private_key_pem", "private_key_openssh", "private_key_pem_pkcs8"},
	"aws_iam_access_key":   {"secret", "ses_smtp_password_v4", "encrypted_secret"},
}

// schemaSensitive names the top-level attributes of a resource or data
// source type that the provider schema marks sensitive, or that hold a
// nested attribute or block that is.
func schemaSensitive(loaded map[string]Loaded, mode, typ string) map[string]bool {
	out := map[string]bool{}
	for _, name := range knownSecrets[typ] {
		out[name] = true
	}
	for _, l := range loaded {
		if l.Schema == nil {
			continue
		}
		schemas := l.Schema.ResourceSchemas
		if mode == "data" {
			schemas = l.Schema.DataSourceSchemas
		}
		rs, ok := schemas[typ]
		if !ok || rs == nil || rs.Block == nil {
			continue
		}
		for name, a := range rs.Block.Attributes {
			if a != nil && (a.Sensitive || nestedSensitive(a.AttributeNestedType)) {
				out[name] = true
			}
		}
		for name, nb := range rs.Block.NestedBlocks {
			if nb != nil && blockSensitive(nb.Block) {
				out[name] = true
			}
		}
	}
	return out
}

func blockSensitive(b *tfjson.SchemaBlock) bool {
	if b == nil {
		return false
	}
	for _, a := range b.Attributes {
		if a != nil && (a.Sensitive || nestedSensitive(a.AttributeNestedType)) {
			return true
		}
	}
	for _, nb := range b.NestedBlocks {
		if nb != nil && blockSensitive(nb.Block) {
			return true
		}
	}
	return false
}

func nestedSensitive(n *tfjson.SchemaNestedAttributeType) bool {
	if n == nil {
		return false
	}
	for _, a := range n.Attributes {
		if a != nil && (a.Sensitive || nestedSensitive(a.AttributeNestedType)) {
			return true
		}
	}
	return false
}

var (
	secretWords = []string{"password", "passwd", "secret", "private_key", "token", "credential", "api_key", "access_key",
		"key_material", "connection_string", "primary_key", "secondary_key", "passphrase", "_pem", "sas_url", "auth_key"}
	// Names with a secret word that hold no secret: references to it,
	// its length or rotation settings.
	notSecretEnds = []string{"_arn", "_arns", "_id", "_ids", "_name", "_names", "_length", "_version", "_versions",
		"_enabled", "_type", "_count", "_days", "_policy", "_rotation", "_rotation_days", "_expiration", "_expires", "_wo_version"}
)

// secretName says whether an attribute name says it holds a secret.
func secretName(name string) bool {
	n := strings.ToLower(name)
	for _, end := range notSecretEnds {
		if strings.HasSuffix(n, end) {
			return false
		}
	}
	for _, w := range secretWords {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

// maskNamed masks a value whose name says it holds a secret, and the
// same inside nested objects.
func maskNamed(name string, v any) any {
	if v == nil || emptyValue(v) {
		return v
	}
	if secretName(name) {
		if _, isBool := v.(bool); !isBool {
			return masked
		}
	}
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = maskNamed(k, e)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = maskNamed("", e)
		}
		return out
	}
	return v
}

// DeployedObject is a managed resource instance of a state with its
// values, secrets included: for checks that run in process, such as the
// policy pack, never for the model.
type DeployedObject struct {
	Address string
	Type    string
	Name    string
	Values  map[string]any
}

// DeployedObjects reads the managed resource instances of a state file.
func DeployedObjects(statePath string) ([]DeployedObject, error) {
	objs, err := readStateObjects(statePath)
	if err != nil {
		return nil, err
	}
	var out []DeployedObject
	for _, o := range objs {
		if o.Mode == "data" {
			continue
		}
		out = append(out, DeployedObject{Address: o.Address, Type: o.Type, Name: o.Name, Values: o.Attributes})
	}
	return out, nil
}
