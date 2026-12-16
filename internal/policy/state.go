package policy

import (
	"sort"
	"strings"
)

// StateObject is one deployed resource instance with its values.
type StateObject struct {
	Address string
	Type    string
	Name    string
	Values  map[string]any
}

// identityKeys are the attributes other objects use to point at an
// object: its id, its ARN, and a bucket's name.
var identityKeys = []string{"id", "arn", "bucket"}

// FromState builds the input from deployed objects: their values, and
// the references the rules follow rebuilt from values that name another
// object (its id, ARN or bucket name), where a plan would take them from
// the configuration. Nothing is unknown in a state.
func FromState(objects []StateObject) *Input {
	in := &Input{Source: "state"}
	// Settings objects often share their parent's id (a bucket's public
	// access block has the bucket's name as id): of several objects with
	// one id, the one whose type the others' types extend owns it
	// (aws_s3_bucket before aws_s3_bucket_public_access_block).
	claims := map[string][]StateObject{}
	for _, o := range objects {
		for _, k := range identityKeys {
			v, ok := o.Values[k].(string)
			if !ok || v == "" {
				continue
			}
			if c := claims[v]; len(c) == 0 || c[len(c)-1].Address != o.Address {
				claims[v] = append(c, o)
			}
		}
	}
	owner := map[string]string{}
	for v, c := range claims {
		for _, cand := range c {
			parent := true
			for _, other := range c {
				if other.Address != cand.Address && !strings.HasPrefix(other.Type, cand.Type) {
					parent = false
				}
			}
			if parent {
				owner[v] = cand.Address
				break
			}
		}
	}
	refTo := func(v any, self string) string {
		s, ok := v.(string)
		if !ok || s == "" {
			return ""
		}
		if addr := owner[s]; addr != "" && addr != self {
			return addr
		}
		return ""
	}
	for _, o := range objects {
		r := Resource{Address: o.Address, Type: o.Type, Name: o.Name, Mode: "managed", Values: o.Values, Refs: map[string][]string{}}
		for attr, v := range o.Values {
			switch t := v.(type) {
			case string:
				if addr := refTo(t, o.Address); addr != "" {
					r.Refs[attr] = []string{addr}
				}
			case []any:
				for _, e := range t {
					if addr := refTo(e, o.Address); addr != "" {
						r.Refs[attr] = appendUnique(r.Refs[attr], addr)
					}
				}
			}
		}
		for attr := range r.Refs {
			sort.Strings(r.Refs[attr])
		}
		in.Resources = append(in.Resources, r)
	}
	return in
}
