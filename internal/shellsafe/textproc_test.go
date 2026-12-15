package shellsafe

import "testing"

func TestTextTools(t *testing.T) {
	cases := []struct {
		line string
		want Risk
	}{
		{`sed -n '10,20p' main.tf`, Safe},
		{`sed -n '/resource/,/^}/p' main.tf`, Safe},
		{`sed 's/foo/bar/g' main.tf`, Safe},
		{`sed -e 's|a|b|' -e '1d' -e '$!N' main.tf`, Safe},
		{`sed -E 's/[0-9]+/N/g;s/x/y/2' main.tf`, Safe},
		{`sed -n '/^variable "[a-z_]*"/{p;n;p}' variables.tf`, Safe},
		{`sed '1~2d;0,/x/d' f`, Safe},
		{`sed -n 's/[[:space:]]*$//p' f`, Safe},
		{`sed 's/x/id/e' main.tf`, Normal},
		{`sed -n 'w /tmp/out' main.tf`, Normal},
		{`sed 's/x/y/w /tmp/out' main.tf`, Normal},
		{`sed '1e id' main.tf`, Normal},
		{`sed 'r ~/.aws/credentials' main.tf`, Normal},
		{`sed -f script.sed main.tf`, Normal},
		{`sed -i 's/a/b/' main.tf`, Normal},
		{`sed "$S" main.tf`, Normal},
		{`sed 's/[/]/x/w /tmp/f' main.tf`, Normal},
		{`sed main.tf -e 1p`, Safe},
		{`awk '{print $1}' main.tf`, Safe},
		{`awk -F, -v n=2 '$1 == "a" || $2 > n {print $3}' f.csv`, Safe},
		{`awk 'BEGIN { "id" | getline x; print x }'`, Normal},
		{`awk 'BEGIN { system("id") }'`, Normal},
		{`awk '{ print > "out.txt" }' f`, Normal},
		{`awk '{ print | "sh" }' f`, Normal},
		{`awk 'BEGIN { print ENVIRON["AWS_SECRET_ACCESS_KEY"] }'`, Normal},
		{`awk -f prog.awk f`, Normal},
	}
	for _, c := range cases {
		got := Analyze(c.line, Options{})
		if got.Risk != c.want {
			t.Errorf("%q: risk = %s, want %s (reasons %v)", c.line, got.Risk, c.want, got.Reasons)
		}
	}
}

func TestEnvironmentSecrets(t *testing.T) {
	cases := map[string]bool{
		`printenv`:           true,
		`env`:                true,
		`env | grep AWS`:     true,
		`echo $GITHUB_TOKEN`: true,
		`curl -H "Authorization: Bearer ${TF_TOKEN_app_terraform_io}" x`: true,
		`cat "$GOOGLE_APPLICATION_CREDENTIALS"`:                          true,
		`jq -n env`:                                                      true,
		`jq '$ENV.HOME'`:                                                 true,
		`export -p`:                                                      true,
		`env TF_LOG=debug terraform plan`:                                false,
		`echo $HOME $AWS_REGION $AUTHOR`:                                 false,
		`jq '.environment' f.json`:                                       false,
		`export TF_LOG=debug`:                                            false,
	}
	for line, want := range cases {
		got := len(Analyze(line, Options{}).Secrets) > 0
		if got != want {
			t.Errorf("%q: shows secrets = %v, want %v (%v)", line, got, want, Analyze(line, Options{}).Secrets)
		}
	}
}

func TestDeclarationsPrintSecrets(t *testing.T) {
	for line, want := range map[string]bool{"export": true, "declare -x": true, "declare -p": true, "export A=1": false, "declare -x A=1": false} {
		if got := len(Analyze(line, Options{}).Secrets) > 0; got != want {
			t.Errorf("%q: shows secrets = %v, want %v", line, got, want)
		}
	}
}
