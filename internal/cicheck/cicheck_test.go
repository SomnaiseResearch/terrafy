package cicheck

import (
	"strings"
	"testing"
)

// TestCheckFindsTheCIMistakes: a workflow with each mistake gets each
// finding on the right line; the workflow /ci is meant to write gets none.
func TestCheckFindsTheCIMistakes(t *testing.T) {
	bad := `name: terraform
on:
  pull_request_target:
jobs:
  deploy:
    runs-on: ubuntu-24.04
    env:
      AWS_SECRET_ACCESS_KEY: ${{ secrets.AWS_SECRET }}
    steps:
      - uses: actions/checkout@v4
        with:
          ref: ${{ github.event.pull_request.head.sha }}
      - uses: aws-actions/configure-aws-credentials@v4
        with:
          aws-access-key-id: ${{ secrets.AWS_KEY_ID }}
      - run: |
          terraform init
          terraform apply -auto-approve
`
	fs, err := Check([]byte(bad))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, f := range fs {
		got[f.ID] = f.Line
	}
	want := map[string]int{
		"TFY-CI-006": 5,  // job without permissions
		"TFY-CI-002": 8,  // first: the env secret (the with key is line 15)
		"TFY-CI-001": 10, // checkout@v4 (first of two)
		"TFY-CI-005": 12, // head checkout under pull_request_target
		"TFY-CI-003": 17, // init without -lockfile=readonly
		"TFY-CI-004": 18, // apply on a pull request trigger
	}
	first := map[string]int{}
	for _, f := range fs {
		if _, ok := first[f.ID]; !ok {
			first[f.ID] = f.Line
		}
	}
	for id, line := range want {
		if first[id] != line {
			t.Errorf("%s: line %d, want %d (all: %v)", id, first[id], line, got)
		}
	}
	good := `name: terraform
on:
  push:
    branches: [main]
permissions:
  contents: read
  id-token: write
jobs:
  apply:
    runs-on: ubuntu-24.04
    environment: production
    steps:
      - uses: actions/checkout@3d3c42e5f6dd1f24a8f8b0d1f57d8f15a0c7a38e # v6.0.0
      - uses: aws-actions/configure-aws-credentials@dc15517bef6b1d2dbba9c6871a971c61ecfbc08e # v6.3.2
        with:
          role-to-assume: arn:aws:iam::123456789012:role/deploy
          aws-region: eu-central-1
      - run: terraform init -input=false -lockfile=readonly
      - run: terraform plan -input=false -out=tfplan
      - run: terraform apply -input=false tfplan
`
	if fs, err := Check([]byte(good)); err != nil || len(fs) != 0 {
		t.Fatalf("the good workflow got %v, %v", fs, err)
	}
	// Apply without a plan file on push is noted, not refused.
	push := strings.Replace(good, "terraform apply -input=false tfplan", "terraform apply -auto-approve -input=false", 1)
	fs, _ = Check([]byte(push))
	if len(fs) != 1 || fs[0].ID != "TFY-CI-007" || fs[0].Line != 20 {
		t.Fatalf("apply without a plan file: %v", fs)
	}
}
