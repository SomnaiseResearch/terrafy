package tui

import "strings"

// settingHelp explains each setting and its values. The settings panel
// shows it under the chosen row, the selection lists next to each value.
var settingHelp = map[string]struct {
	about  string
	values map[string]string
}{
	"Model": {"The model Terrafy works with. Enter lists the models of the providers that have a key; any provider/model id can be typed.", nil},
	"Reasoning effort": {"How long the model thinks before it answers. Higher is slower and costs more. The list shows the levels the current model accepts.", map[string]string{
		"low":    "quick answers for small, clear changes",
		"medium": "a balance of speed and care",
		"high":   "thorough; right for most infrastructure work",
		"xhigh":  "deeper reasoning for hard refactors and debugging",
		"max":    "everything the model has; slow and expensive",
	}},
	"Mode": {"How often Terrafy asks before it acts. shift+tab cycles it in the conversation.", map[string]string{
		"normal":       "Terrafy asks before edits and commands",
		"accept-edits": "file edits run without asking; commands still ask",
		"plan":         "read only: Terrafy investigates and proposes a plan",
		"auto":         "normal actions run without asking; dangerous ones still ask",
	}},
	"Deployment target": {"Where changes may be applied.", map[string]string{
		"sandbox": "applies go to the local AWS emulator only",
		"none":    "no applies at all, for review and planning",
		"cloud":   "real applies, each from a plan of this session and confirmed by typing; this session only",
	}},
	"Shell sandbox": {"A second line of defense for shell commands. Applies to new sessions.", map[string]string{
		"auto": "on macOS, shell commands cannot read state files or private keys",
		"off":  "only the check of the command line",
	}},
	"Terraform guard": {"Watches the Terraform runs that scripts and Makefiles start. Applies to new sessions.", map[string]string{
		"auto": "every terraform, tofu and terragrunt a script starts is checked like a typed command",
		"off":  "only the command line itself is checked",
	}},
	"Gate": {"Checks changed Terraform before Terrafy says it is done.", map[string]string{
		"on":  "schema, validate, offline plan, destroy check, structure, policies and scanners",
		"off": "no checks at the end of a turn",
	}},
	"Blocks from": {"The lowest severity that makes Terrafy keep working before it answers.", map[string]string{
		"critical": "only critical findings block",
		"high":     "high and critical findings block",
		"medium":   "medium findings block too",
		"low":      "every finding blocks",
	}},
	"Rounds": {"How often Terrafy goes back to fix blocking findings before it reports what remains.", nil},
	"Offline plan": {"A plan with every provider mocked: it needs no credentials and runs no program of the configuration.", map[string]string{
		"note":  "plan errors are reported",
		"block": "plan errors block like findings",
		"off":   "no offline plan",
	}},
	"Sandbox deployment": {"Applies changed AWS root modules in the local emulator at the end of a turn and destroys them again.", map[string]string{
		"off":   "no deployment",
		"note":  "deployment failures are reported",
		"block": "deployment failures block",
	}},
	"Context management": {"How the conversation stays within the model's context window.", map[string]string{
		"self": "the model sees a meter and prunes and summarizes its own history",
		"auto": "Terrafy compacts the conversation when the window fills",
		"off":  "the history is never edited",
	}},
	"Theme": {"Colors of the interface.", map[string]string{
		"auto":  "follows the background of the terminal",
		"dark":  "for dark terminals",
		"light": "for light terminals",
	}},
	"Reasoning": {"How the model's reasoning shows in the conversation.", map[string]string{
		"line": "its first line; ctrl+o shows the latest in full",
		"full": "all of it",
		"off":  "not shown; ctrl+o still shows the latest",
	}},
	"Notifications": {"How Terrafy calls you back while the terminal is in the background: when a turn of more than 15 seconds ends, or it waits for your approval or an answer.", map[string]string{
		"auto": "a desktop notification and the bell (iTerm2, WezTerm, Ghostty, kitty, Windows Terminal and others)",
		"bell": "only the bell",
		"off":  "nothing",
	}},
	"Emulator": {"The local AWS emulator for sandbox applies; needs Docker.", map[string]string{
		"auto":         "Floci",
		"floci":        "Floci, MIT licensed",
		"aws-emulator": "the official AWS Emulator; S3 buckets need hashicorp/aws below 6.23",
		"moto":         "moto, Apache-2.0 licensed",
		"localstack":   "LocalStack; needs LOCALSTACK_AUTH_TOKEN",
	}},
	"Search service": {"", map[string]string{
		"auto":       "services with a key first, then SearXNG, then the free services in turn, DuckDuckGo last",
		"brave":      "Brave Search; needs a key, the free services rescue a failed search",
		"tavily":     "Tavily; needs a key, the free services rescue a failed search",
		"exa":        "Exa with a key, higher limits; the free services rescue a failed search",
		"searxng":    "your own SearXNG instance",
		"parallel":   "Parallel's free search, no key",
		"exa-free":   "Exa's free search, no key, rate limited",
		"keenable":   "Keenable's free search, no key, rate limited",
		"duckduckgo": "DuckDuckGo; limits automated queries",
	}},
	"Free services": {"Search and page reading through services that need no key: Parallel, Exa and Keenable, asked in turn, DuckDuckGo last. Queries and the URLs of pages read this way go to them.", map[string]string{
		"on":  "used when no key answers, and to read pages that block direct requests",
		"off": "only services with a key and SearXNG",
	}},
	"Main cloud": {"The cloud Terrafy builds for when a request names none, so it does not have to ask.", map[string]string{
		"auto":  "taken from the request or the workspace; Terrafy asks when neither names one",
		"aws":   "Amazon Web Services",
		"azure": "Microsoft Azure",
		"gcp":   "Google Cloud",
	}},
}

// describe adds the help texts to the settings.
func describe(items []setting) []setting {
	for i := range items {
		h, ok := settingHelp[items[i].label]
		if !ok && strings.HasPrefix(items[i].label, "Scanner ") {
			name := strings.TrimPrefix(items[i].label, "Scanner ")
			items[i].about = "Runs " + name + " in the quality gate and in scans when it is installed."
			items[i].desc = map[string]string{"on": "runs when installed", "off": "skipped"}
			continue
		}
		if ok {
			if items[i].about == "" {
				items[i].about = h.about
			}
			items[i].desc = h.values
		}
	}
	return items
}
