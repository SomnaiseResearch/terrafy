package tui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/SomnaiseResearch/terrafy/internal/agent"
	"github.com/SomnaiseResearch/terrafy/internal/app"
	"github.com/SomnaiseResearch/terrafy/internal/config"
	"github.com/SomnaiseResearch/terrafy/internal/llm"
	"github.com/SomnaiseResearch/terrafy/internal/permission"
	"github.com/SomnaiseResearch/terrafy/internal/tools"
	"github.com/SomnaiseResearch/terrafy/internal/ui"
)

// qaModel is a model with an app on DeepSeek Flash (three effort levels)
// that prints into a screen the test can read.
func qaModel(t *testing.T) model {
	t.Helper()
	t.Cleanup(func() { ui.SetTheme("auto") })
	a := &app.App{Cfg: config.Defaults(), Home: t.TempDir()}
	a.Agent = agent.New(agent.Options{Model: llm.LookupModel("deepseek", "deepseek-flash")}, func(agent.Event) {})
	m := pasteModel()
	m.app = a
	m.screen = &screenState{}
	m.streaming, m.thinking = &strings.Builder{}, &strings.Builder{}
	return m
}

// printed returns what the model printed since the last call, without
// colours.
func printed(m model) string {
	out := ansi.Strip(strings.Join(m.screen.lines, "\n"))
	m.screen.lines = nil
	return out
}

func runText(m model, text string) (model, string) {
	tm, _ := m.runCommand(text)
	nm := tm.(model)
	return nm, printed(nm)
}

func savedConfig(t *testing.T, m model) string {
	t.Helper()
	data, _ := os.ReadFile(filepath.Join(m.app.Home, "config.toml"))
	return string(data)
}

// TestValueCommandsWorkLikeTheList: a value typed after /effort, /gate or
// /theme is checked against the values the list offers and saved like a
// choice in it. Before, /gate bogus said "off", /theme bogus said "Theme
// set.", /effort medium was taken on a model without medium, and none of
// them was saved.
func TestValueCommandsWorkLikeTheList(t *testing.T) {
	m := qaModel(t)
	var out string
	if m, out = runText(m, "/effort medium"); !strings.Contains(out, "use low, high or max") || m.app.Agent.Effort() == "medium" {
		t.Fatalf("/effort medium on DeepSeek Flash printed %q, effort %q", out, m.app.Agent.Effort())
	}
	if m, out = runText(m, "/gate bogus"); !strings.Contains(out, "use on or off") {
		t.Fatalf("/gate bogus printed %q", out)
	}
	if m, out = runText(m, "/theme bogus"); !strings.Contains(out, "use auto, dark or light") {
		t.Fatalf("/theme bogus printed %q", out)
	}
	for _, c := range []string{"/effort max", "/theme light"} {
		if m, out = runText(m, c); !strings.Contains(out, "saved") {
			t.Fatalf("%s printed %q", c, out)
		}
	}
	if m.app.Agent.Effort() != "max" || m.app.Cfg.UI.Theme != "light" || ui.Current().Dark {
		t.Fatalf("effort %q, theme %q, dark %v", m.app.Agent.Effort(), m.app.Cfg.UI.Theme, ui.Current().Dark)
	}
	saved := savedConfig(t, m)
	for _, want := range []string{"max", "light"} {
		if !strings.Contains(saved, want) {
			t.Fatalf("config.toml lacks %q:\n%s", want, saved)
		}
	}
	// auto takes effect too: before, the light colours stayed.
	if m, _ = runText(m, "/theme auto"); ui.Current().Dark != ui.New("auto").Dark || m.app.Cfg.UI.Theme != "auto" {
		t.Fatal("/theme auto kept the light colours")
	}
}

// TestSettingsSearchTakesSpaces: a space typed into the settings search
// is part of the search. It used to change the chosen setting: typing
// "gate on" switched the quality gate off and saved it.
func TestSettingsSearchTakesSpaces(t *testing.T) {
	gate := "on"
	m := qaModel(t)
	m.settings = &settingsState{items: []setting{{section: "Quality gate", label: "Gate", choices: []string{"on", "off"},
		get: func(*model) string { return gate },
		set: func(_ *model, v string) (string, any, error) { gate = v; return "", nil, nil }}}}
	for _, k := range []tea.KeyPressMsg{typed("g"), typed("a"), typed("t"), typed("e"), {Code: tea.KeySpace, Text: " "}, typed("o")} {
		tm, _ := m.settingsKey(k)
		m = tm.(model)
	}
	if gate != "on" || m.settings.filter != "gate o" {
		t.Fatalf("gate %q, search %q", gate, m.settings.filter)
	}
}

// TestCloudChoiceWarns: choosing cloud in the target list warns about real
// applies, as /target cloud does.
func TestCloudChoiceWarns(t *testing.T) {
	m := qaModel(t)
	it := setting{label: "Deployment target", choices: []string{"sandbox", "none", "cloud"},
		get: func(*model) string { return "cloud" },
		set: func(*model, string) (string, any, error) { return "", nil, nil }}
	nm, _ := m.settingChosen(it, "cloud")
	if out := printed(nm); !strings.Contains(out, "Real applies are possible now") {
		t.Fatalf("the list choice printed %q", out)
	}
}

// TestSettingsShowEachSectionOnce: the web keys sit with the other web
// settings; the tab bar showed Web twice.
func TestSettingsShowEachSectionOnce(t *testing.T) {
	m := qaModel(t)
	st := &settingsState{items: m.settingItems()}
	seen := map[string]bool{}
	for _, s := range st.sections() {
		if seen[s] {
			t.Fatalf("section %s appears twice: %v", s, st.sections())
		}
		seen[s] = true
	}
}

// TestModelSettingsAreChecked: the main model cannot change while a turn
// runs (the settings went around the check /model has), and the other
// model fields take only provider/model with a known provider.
func TestModelSettingsAreChecked(t *testing.T) {
	m := qaModel(t)
	m.app.ModelKey = "deepseek/deepseek-flash"
	items := map[string]setting{}
	for _, it := range m.settingItems() {
		items[it.label] = it
	}
	m.running = true
	if out := ansi.Strip(m.applySetting(items["Model"], "mock/scripted")); !strings.Contains(out, "Terrafy is working") || m.app.ModelKey != "deepseek/deepseek-flash" {
		t.Fatalf("a model change during a turn: %q, model %q", out, m.app.ModelKey)
	}
	m.running = false
	for _, bad := range []string{"nope", "nosuchprovider/model-1"} {
		if out := ansi.Strip(m.applySetting(items["Model for exploring"], bad)); !strings.HasPrefix(out, "✗") || m.app.Cfg.SmallModel != "" {
			t.Fatalf("%q was accepted: %q", bad, out)
		}
	}
	if out := ansi.Strip(m.applySetting(items["Model for goal checks"], "deepseek/deepseek-flash")); !strings.Contains(out, "saved") {
		t.Fatalf("a valid model was refused: %q", out)
	}
}

// TestHelpColumnsAlign: descriptions start in one column; the padding was
// measured on styled text, so nothing lined up.
func TestHelpColumnsAlign(t *testing.T) {
	cols := map[int]int{}
	for _, line := range strings.Split(ansi.Strip(helpText(commands)), "\n") {
		if !strings.HasPrefix(line, "  ") {
			continue
		}
		body := strings.TrimLeft(line, " ")
		// the description starts after the first run of two or more spaces
		if i := strings.Index(body, "  "); i > 0 {
			rest := body[i:]
			cols[len(line)-len(body)+i+len(rest)-len(strings.TrimLeft(rest, " "))]++
		}
	}
	if len(cols) != 1 {
		t.Fatalf("descriptions start in %d columns: %v", len(cols), cols)
	}
}

// TestLastGoalRound: the last check says the rounds are used up instead
// of "round 9 of 8".
func TestLastGoalRound(t *testing.T) {
	mid := ansi.Strip(renderGoal(agent.Event{Kind: agent.EvGoal, Text: "not yet", GoalRound: 2, GoalMax: 8}, 100))
	last := ansi.Strip(renderGoal(agent.Event{Kind: agent.EvGoal, Text: "not yet", GoalRound: 8, GoalMax: 8}, 100))
	if !strings.Contains(mid, "round 3 of 8") || strings.Contains(last, "round 9") || !strings.Contains(last, "after 8 rounds") {
		t.Fatalf("middle %q, last %q", mid, last)
	}
}

// TestCompactWithNothingToCompact says so instead of printing nothing.
func TestCompactWithNothingToCompact(t *testing.T) {
	m, out := runText(qaModel(t), "/compact")
	if !strings.Contains(out, "Nothing to compact yet") || m.running {
		t.Fatalf("printed %q, running %v", out, m.running)
	}
}

// TestNarrowTerminal: at 60 columns the status line keeps the model and
// the header lines stay beside the mark instead of wrapping into it.
func TestNarrowTerminal(t *testing.T) {
	m := qaModel(t)
	m.app.ModelKey = "deepseek/deepseek-flash"
	m.app.Loaded = &config.Result{}
	m.app.Root = t.TempDir()
	perms, err := permission.New(permission.Config{Root: m.app.Root})
	if err != nil {
		t.Fatal(err)
	}
	m.app.Perms = perms
	m.width = 60
	if s := ansi.Strip(m.statusLine(60)); !strings.Contains(s, "deepseek-flash") || ansi.StringWidth(s) > 60 {
		t.Fatalf("status line %q", s)
	}
	for _, line := range strings.Split(m.welcomeText(), "\n") {
		if w := ansi.StringWidth(line); w > 60 {
			t.Fatalf("a header line is %d wide: %q", w, ansi.Strip(line))
		}
	}
}

// TestEscGivesQueuedMessagesBack: after an interrupt the queued messages
// wait in the input; they used to be sent at once although the screen
// asked what to do instead.
func TestEscGivesQueuedMessagesBack(t *testing.T) {
	m := qaModel(t)
	cancelled := false
	m.running, m.cancel = true, func() { cancelled = true }
	m.queue = []string{"first", "second"}
	tm, _ := m.Update(keyEsc)
	m = tm.(model)
	if !cancelled || len(m.queue) != 0 || m.input.Value() != "first\nsecond" {
		t.Fatalf("cancelled %v, queue %v, input %q", cancelled, m.queue, m.input.Value())
	}
}

// TestWrapKeepsWordsAndIndent: conversation lines wrap between words and
// keep their indent; they were cut mid-word at column 0.
func TestWrapKeepsWordsAndIndent(t *testing.T) {
	got := wrapLine("  the model id is unknown here", 14)
	want := []string{"  the model id", "  is unknown", "  here"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("wrapped %q", got)
	}
}

// TestUndoNamesRemovedFiles: a file the turn created is reported as
// removed, not as restored.
func TestUndoNamesRemovedFiles(t *testing.T) {
	dir := t.TempDir()
	changed, created := filepath.Join(dir, "main.tf"), filepath.Join(dir, "outputs.tf")
	if err := os.WriteFile(changed, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := qaModel(t)
	m.app.Env = &tools.Env{Root: dir, WorkDir: dir, Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints(), OutputLimit: 1 << 20}
	cp := m.app.Env.Checkpoints
	cp.BeginTurn()
	cp.Snapshot(changed)
	cp.Snapshot(created)
	_ = os.WriteFile(changed, []byte("new"), 0o644)
	_ = os.WriteFile(created, []byte("x"), 0o644)
	m, out := runText(m, "/undo")
	if !strings.Contains(out, "Restored: main.tf") || !strings.Contains(out, "Removed (created in that turn): outputs.tf") {
		t.Fatalf("/undo printed %q", out)
	}
	if _, out = runText(m, "/undo"); !strings.Contains(out, "Nothing to undo.") {
		t.Fatalf("a second /undo printed %q", out)
	}
}

// TestCommandResultsShowTheirText: /map, /check and /sandbox status show
// what the tool found, not only its one-line summary.
func TestCommandResultsShowTheirText(t *testing.T) {
	ev := agent.Event{Kind: agent.EvToolEnd, ToolName: "tf_map", Result: &tools.Result{Content: "modules/app\n  aws_s3_bucket.logs", Summary: "1 modules"}}
	if out := ansi.Strip(renderCommandEnd(ev, 100)); !strings.Contains(out, "aws_s3_bucket.logs") {
		t.Fatalf("/map showed %q", out)
	}
}

// TestModeIsForTheSession: a mode chosen in the list holds for this
// session, as shift+tab and /auto do; saving auto made every later
// session start in auto.
func TestModeIsForTheSession(t *testing.T) {
	m := qaModel(t)
	perms, err := permission.New(permission.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	m.app.Perms = perms
	m, out := runText(m, "/mode auto")
	if m.app.Perms.Mode() != permission.ModeAuto || strings.Contains(out, "saved") || strings.Contains(savedConfig(t, m), "mode") {
		t.Fatalf("mode %q, printed %q, saved %q", m.app.Perms.Mode(), out, savedConfig(t, m))
	}
}

// TestSettingsSearchSkipsLinksAndTakesWords: a search looks at names and
// descriptions, not at the links in hints, and every word must match.
func TestSettingsSearchSkipsLinksAndTakesWords(t *testing.T) {
	st := &settingsState{items: []setting{
		{section: "API keys", label: "Anthropic", hint: "paste the key, or none to remove it; console.anthropic.com/settings/keys"},
		{section: "Cloud", label: "AWS region", hint: "the region plans and imports use"},
	}}
	for q, want := range map[string]string{"settings": "", "aws region": "AWS region", "region aws": "AWS region", "anthropic": "Anthropic"} {
		st.filter = q
		var got []string
		for _, i := range st.rows() {
			got = append(got, st.items[i].label)
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%q found %v, want %q", q, got, want)
		}
	}
}

// TestSettingsKeyCanBeRemoved: none removes a saved key (an empty field
// keeps it), and esc on an edit leaves no old message behind.
func TestSettingsKeyCanBeRemoved(t *testing.T) {
	m := qaModel(t)
	removed := false
	key := setting{section: "API keys", label: "Anthropic", secret: true,
		get: func(*model) string { return "-" },
		set: func(_ *model, v string) (string, any, error) { removed = v == ""; return "", nil, nil }}
	in := focusedField()
	in.SetValue("None")
	m.settings = &settingsState{items: []setting{key}, editing: true, input: in}
	tm, _ := m.settingsKey(keyEnter)
	m = tm.(model)
	if !removed || !strings.Contains(ansi.Strip(m.settings.message), "Anthropic cleared") {
		t.Fatalf("removed %v, message %q", removed, m.settings.message)
	}
	m.settings.editing = true
	tm, _ = m.settingsKey(keyEsc)
	if msg := tm.(model).settings.message; msg != "" {
		t.Fatalf("esc kept the message %q", msg)
	}
}

// TestCommandErrorsShowTheReason: a command's error is shown whole; the
// one-line summary cut "/validate nonexistent" off before the reason.
func TestCommandErrorsShowTheReason(t *testing.T) {
	msg := "stat /private/var/folders/xy/projects/terraform/modules/nonexistent: no such file or directory"
	ev := agent.Event{Kind: agent.EvToolEnd, ToolName: "tf_validate", Result: &tools.Result{Content: msg, IsError: true}}
	out := ansi.Strip(renderCommandEnd(ev, 60))
	if !strings.Contains(out, msg) {
		t.Fatalf("the error was cut: %q", out)
	}
}

// TestSandboxChoiceEchoesOnce: the /sandbox list runs the choice without
// echoing a second command line.
func TestSandboxChoiceEchoesOnce(t *testing.T) {
	m := qaModel(t)
	m.app.Tools = tools.NewRegistry()
	m, _ = runText(m, "/sandbox")
	if m.picker == nil {
		t.Fatal("/sandbox opened no list")
	}
	nm, _ := m.picker.apply(m, "status")
	if out := printed(nm); strings.Contains(out, "› /sandbox") {
		t.Fatalf("the choice echoed again: %q", out)
	}
}

// TestSettingsLinesAreClipped: the header and the key line end in an
// ellipsis at a narrow width instead of being cut by the terminal.
func TestSettingsLinesAreClipped(t *testing.T) {
	m := qaModel(t)
	m.settings = &settingsState{items: m.settingItems()}
	for _, line := range strings.Split(ansi.Strip(m.settingsView(50)), "\n") {
		if w := ansi.StringWidth(line); w > 50 {
			t.Fatalf("a settings line is %d wide: %q", w, line)
		}
	}
}

// TestUpgradePrompt: /upgrade needs a provider, takes an optional version
// it checks, and starts with the tf_upgrade report.
func TestUpgradePrompt(t *testing.T) {
	if p, note := upgradePrompt(""); p != "" || !strings.Contains(note, "/upgrade <provider>") {
		t.Fatalf("no provider: %q %q", p, note)
	}
	if p, _ := upgradePrompt("aws six"); p != "" {
		t.Fatal("six was taken as a version")
	}
	p, note := upgradePrompt("aws 6")
	if !strings.Contains(p, `tf_upgrade with provider "aws" and to "6"`) || !strings.Contains(p, "tf_init with upgrade") || !strings.Contains(note, "aws to 6") {
		t.Fatalf("prompt %q, note %q", p, note)
	}
	if p, _ := upgradePrompt("hashicorp/google"); !strings.Contains(p, "to latest") {
		t.Fatalf("no version: %q", p)
	}
}

// pngBytes is a valid 1x1 PNG.
var pngBytes = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R', 0, 0, 0, 1, 0, 0, 0, 1, 8, 2, 0, 0, 0, 0x90, 0x77, 0x53, 0xde,
	0, 0, 0, 12, 'I', 'D', 'A', 'T', 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0, 0, 0x03, 0x01, 0x01, 0x00, 0x18, 0xdd, 0x8d, 0xb0,
	0, 0, 0, 0, 'I', 'E', 'N', 'D', 0xae, 0x42, 0x60, 0x82}

// TestImageMentionsAttachImages: @diagram.png attaches the image for the
// model to see instead of skipping a binary file; a protected image stays
// out.
func TestImageMentionsAttachImages(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"diagram.png", "secret.png"} {
		if err := os.WriteFile(filepath.Join(dir, name), pngBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	text, attached, images := attachMentions("build @diagram.png and @secret.png", dir, func(p string) bool { return strings.HasSuffix(p, "secret.png") })
	if len(images) != 1 || images[0].MediaType != "image/png" || len(images[0].Data) != len(pngBytes) {
		t.Fatalf("images %+v", images)
	}
	if strings.Join(attached, ",") != "diagram.png" || !strings.Contains(text, "[image diagram.png is attached]") {
		t.Fatalf("attached %v, text %q", attached, text)
	}
}

// TestQueuedMessagesKeepTheTypedText: a message typed during a turn waits
// as typed; it waited with the attached file contents, which the screen
// then echoed and esc put back into the input.
func TestQueuedMessagesKeepTheTypedText(t *testing.T) {
	m := qaModel(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("resource \"null_resource\" \"x\" {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	perms, err := permission.New(permission.Config{Root: dir})
	if err != nil {
		t.Fatal(err)
	}
	m.app.Perms, m.app.WorkDir = perms, dir
	m.running = true
	tm, _ := m.submit("explain @main.tf")
	if q := tm.(model).queue; len(q) != 1 || q[0] != "explain @main.tf" {
		t.Fatalf("queue %q", q)
	}
}

// TestRefusedImageIsDropped: when the model refuses an image, it leaves
// the conversation, so the next request does not fail the same way.
func TestRefusedImageIsDropped(t *testing.T) {
	m := qaModel(t)
	img := llm.Part{Kind: llm.PartImage, MediaType: "image/png", Data: pngBytes}
	m.app.Agent.SetHistory([]llm.Message{{Role: llm.RoleUser, Parts: []llm.Part{{Kind: llm.PartText, Text: "see"}, img}}})
	tm, _ := m.Update(runDoneMsg{err: errors.New("400: image input is not supported by this model")})
	if out := ansi.Strip(strings.Join(tm.(model).outbox, "\n")); !strings.Contains(out, "does not read images") {
		t.Fatalf("printed %q", out)
	}
	for _, part := range m.app.Agent.History()[0].Parts {
		if part.Kind == llm.PartImage {
			t.Fatal("the image stayed")
		}
	}
}

// TestStatusLineCountsShells: running background shells show next to the
// mode, and /shells lists them and stops one.
func TestStatusLineCountsShells(t *testing.T) {
	m := qaModel(t)
	dir := t.TempDir()
	perms, err := permission.New(permission.Config{Root: dir})
	if err != nil {
		t.Fatal(err)
	}
	m.app.Perms = perms
	m.app.ModelKey = "deepseek/deepseek-flash"
	m.app.Env = &tools.Env{Root: dir, WorkDir: dir, Files: tools.NewFileTracker(), Checkpoints: tools.NewCheckpoints(), OutputLimit: 1 << 20, Shells: tools.NewShells()}
	sh, err := m.app.Env.Shells.Start(m.app.Env, "sleep 30", "wait")
	if err != nil {
		t.Fatal(err)
	}
	defer m.app.Env.Shells.StopAll()
	if s := ansi.Strip(m.statusLine(120)); !strings.Contains(s, "1 shell") {
		t.Fatalf("status line %q", s)
	}
	if _, out := runText(m, "/shells"); !strings.Contains(out, "shell-1") || !strings.Contains(out, "running for") {
		t.Fatalf("/shells printed %q", out)
	}
	if _, out := runText(m, "/shells stop shell-1"); !strings.Contains(out, "stopped after") || sh.Running() {
		t.Fatalf("/shells stop printed %q", out)
	}
	if s := ansi.Strip(m.statusLine(120)); strings.Contains(s, "shell") {
		t.Fatalf("a stopped shell is still counted: %q", s)
	}
}

// TestTestPrompt: /test asks for tests that create nothing and for the
// mutation check, for the named module or the root.
func TestTestPrompt(t *testing.T) {
	p := testPrompt("modules/db")
	for _, want := range []string{"the module in modules/db", "command = plan", "mock_provider", "tf_test_mutate", "expect_failures"} {
		if !strings.Contains(p, want) {
			t.Errorf("no %q in %q", want, p)
		}
	}
	if !strings.Contains(testPrompt(""), "the module in the project root") {
		t.Error("no default module")
	}
}
