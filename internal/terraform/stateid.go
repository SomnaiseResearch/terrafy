package terraform

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// StateIdentity is what a state file says about its history: the lineage
// names the history, the serial counts the writes within it.
type StateIdentity struct {
	Lineage string `json:"lineage"`
	Serial  int    `json:"serial"`
}

// ReadStateIdentity reads only the lineage and serial of a state file; the
// rest, secrets included, is skipped by the decoder.
func ReadStateIdentity(path string) (StateIdentity, error) {
	f, err := os.Open(path)
	if err != nil {
		return StateIdentity{}, err
	}
	defer f.Close()
	var id StateIdentity
	if err := json.NewDecoder(f).Decode(&id); err != nil {
		return StateIdentity{}, err
	}
	if id.Lineage == "" {
		return StateIdentity{}, fmt.Errorf("%s has no lineage", path)
	}
	return id, nil
}

// CheckState compares the local state of dir (terraform.tfstate) with its
// backup and with the highest serial seen before for its lineage (seen maps
// lineage to serial). An older copy put back, or a state from another
// history, makes a plan destroy or duplicate what is deployed; that is how
// production data was lost when an older state was restored. ok is false
// when dir has no readable local state.
func CheckState(dir string, seen map[string]int) (id StateIdentity, warnings []string, ok bool) {
	id, err := ReadStateIdentity(filepath.Join(dir, "terraform.tfstate"))
	if err != nil {
		return StateIdentity{}, nil, false
	}
	if b, err := ReadStateIdentity(filepath.Join(dir, "terraform.tfstate.backup")); err == nil {
		switch {
		case b.Lineage != id.Lineage:
			warnings = append(warnings, fmt.Sprintf("terraform.tfstate (lineage %s) comes from another history than its backup (lineage %s): the state file was replaced. A plan against it can create duplicates of deployed objects or destroy objects of the other history.", short(id.Lineage), short(b.Lineage)))
		case b.Serial > id.Serial:
			warnings = append(warnings, fmt.Sprintf("terraform.tfstate (serial %d) is older than its backup (serial %d): an older copy was put back. A plan against it can destroy or recreate what was deployed since.", id.Serial, b.Serial))
		}
	}
	if s, ok := seen[id.Lineage]; ok && s > id.Serial {
		warnings = append(warnings, fmt.Sprintf("Terrafy saw serial %d of this state before; terraform.tfstate now has serial %d: an older copy was put back. Restore the newest state before planning or applying.", s, id.Serial))
	}
	return id, warnings, true
}

func short(lineage string) string {
	if len(lineage) > 8 {
		return lineage[:8]
	}
	return lineage
}
