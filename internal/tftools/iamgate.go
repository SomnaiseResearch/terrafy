package tftools

import (
	"fmt"
	"path/filepath"

	"github.com/SomnaiseResearch/terrafy/internal/iamsim"
)

// iamFindings checks the IAM wiring of a module's workloads offline: a
// service that cannot assume the role it is given blocks; a permission a
// workload needs and its role lacks is a note, since a policy outside
// the module may grant it. Only workloads whose files (or whose role's
// files) the turn changed are reported; checked says whether the module
// has workloads at all. The network wiring of workloads in a VPC comes
// with it (net, netChecked): whether they reach the AWS services they
// call.
func (g *Gate) iamFindings(dir string, files []string) (found []gateFinding, checked bool, net []gateFinding, netChecked bool) {
	m, err := iamsim.Load(dir, g.E.Root)
	if err != nil {
		return nil, false, nil, false
	}
	scope := map[string]bool{}
	for _, f := range files {
		scope[filepath.Base(f)] = true
	}
	inScope := func(r iamsim.Requirement) bool {
		if len(scope) == 0 {
			return true
		}
		for _, f := range r.Files {
			if scope[f] {
				return true
			}
		}
		return false
	}
	if m.Workloads() > 0 {
		checked = true
		for _, r := range m.Requirements() {
			if !inScope(r) {
				continue
			}
			text := "iam: " + r.Text
			if !r.Blocking {
				text += " Check with tf_iam_simulate."
			}
			found = append(found, gateFinding{blocking: r.Blocking, text: text, relay: !r.Blocking})
		}
	}
	if m.NetworkWorkloads() > 0 {
		netChecked = true
		for _, r := range m.NetworkRequirements() {
			if inScope(r) {
				net = append(net, gateFinding{text: "network: " + r.Text, relay: true})
			}
		}
	}
	return found, checked, net, netChecked
}

// iamStage is the gate ladder's iam stage for the findings.
func iamStage(found []gateFinding) (string, string) {
	blocking := 0
	for _, f := range found {
		if f.blocking {
			blocking++
		}
	}
	switch {
	case blocking > 0:
		return "fail", fmt.Sprintf("%d role(s) a service cannot assume", blocking)
	case len(found) > 0:
		return "note", fmt.Sprintf("%d missing permission(s)", len(found))
	}
	return "pass", ""
}
