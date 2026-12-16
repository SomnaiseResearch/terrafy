// A stand-in for the desktop app's Go side, for screenshots of the interface
// in a browser: it answers like Desktop and replays a scripted conversation.
(function () {
  const scenario = location.hash.slice(1) || "start";
  const listeners = {};
  const diff = (path, lines) => "--- a/" + path + "\n+++ b/" + path + "\n@@ -0,0 +1," + lines.length + " @@\n" + lines.map((l) => "+" + l).join("\n") + "\n";
  const main = ['resource "aws_s3_bucket" "logs" {', '  bucket = "acme-access-logs"', "}", "", 'resource "aws_s3_bucket_versioning" "logs" {', "  bucket = aws_s3_bucket.logs.id", "  versioning_configuration {", '    status = "Enabled"', "  }", "}"];
  const done = [
    { kind: "user", text: "Create an S3 bucket for access logs with encryption, versioning and no public access." },
    { kind: "turnStart" },
    { kind: "text", text: "I'll look at the project layout and the locked AWS provider first." }, { kind: "assistantDone" },
    { kind: "toolStart", callId: "1", tool: "tf_map", action: { summary: "Map the Terraform workspace", risk: "normal" } },
    { kind: "toolEnd", callId: "1", tool: "tf_map", result: { summary: "2 root modules, 1 module", content: "envs/prod (root)\nenvs/stage (root)\nmodules/logs" } },
    { kind: "toolStart", callId: "2", tool: "tf_schema", action: { summary: "Schema of aws_s3_bucket (hashicorp/aws 6.75.0)", risk: "normal" } },
    { kind: "toolEnd", callId: "2", tool: "tf_schema", result: { summary: "42 arguments", content: "bucket, bucket_prefix, force_destroy, tags ..." } },
    { kind: "toolStart", callId: "3", tool: "write", action: { summary: "Create modules/logs/main.tf", risk: "normal" } },
    { kind: "toolEnd", callId: "3", tool: "write", result: { summary: "Created modules/logs/main.tf +10 -0", display: { Path: "modules/logs/main.tf", Diff: diff("modules/logs/main.tf", main), Added: 10, Removed: 0, Created: true } } },
    { kind: "toolStart", callId: "4", tool: "edit", action: { summary: "Edit envs/prod/main.tf", risk: "normal" } },
    { kind: "toolEnd", callId: "4", tool: "edit", result: { summary: "Updated envs/prod/main.tf +4 -0", display: { Path: "envs/prod/main.tf", Diff: '--- a/envs/prod/main.tf\n+++ b/envs/prod/main.tf\n@@ -12,3 +12,7 @@\n module "network" {\n   source = "../../modules/network"\n }\n+\n+module "logs" {\n+  source = "../../modules/logs"\n+}\n', Added: 4, Removed: 0 } } },
    { kind: "gate", stage: "schema", status: "running" }, { kind: "gate", stage: "schema", status: "pass" },
    { kind: "gate", stage: "validate", status: "pass" }, { kind: "gate", stage: "plan", status: "pass", text: "3 to add, 0 to change, 0 to destroy" },
    { kind: "gate", stage: "standards", status: "pass" }, { kind: "gate", stage: "structure", status: "note", text: "1 suggestion" },
    { kind: "gate", stage: "scan", status: "pass", text: "0 notes" }, { kind: "gate", stage: "callers", status: "pass", text: "2 root modules" },
    { kind: "gate", stage: "done", status: "pass", text: "modules/logs" },
    { kind: "text", text: "Added the module **logs** with the bucket `acme-access-logs`:\n\n- Versioning is enabled and objects are encrypted with SSE-S3.\n- A public access block keeps every public ACL and policy out.\n- `envs/prod` and `envs/stage` call it; the virtual plan adds three objects in each and changes nothing that exists.\n\n```hcl\nmodule \"logs\" {\n  source = \"../../modules/logs\"\n}\n```\n\nNo credentials here, so nothing was planned against AWS. Run `tf_plan` in `envs/prod` once you are signed in." },
    { kind: "assistantDone" }, { kind: "turnEnd" }, { kind: "idle" },
  ];
  const working = done.slice(0, 9);
  const Desktop = {
    Start: async () => ({ project: "/Users/dev/acme/infrastructure", recent: [], version: "0.5.0", prefs: { theme: scenario === "light" ? "light" : "dark" } }),
    Projects: async () => [
      { root: "/Users/dev/acme/infrastructure", name: "infrastructure", sessions: scenario === "start" ? [] : [
        { id: "s1", title: "Create an S3 bucket for access logs with encryption, versioning and no public access.", updated: Date.now() / 1000 - 20, messages: 12 },
        { id: "s2", title: "Split the network out of the prod root module", updated: Date.now() / 1000 - 7200, messages: 40 },
        { id: "s3", title: "Why does the plan replace the NAT gateway?", updated: Date.now() / 1000 - 86400 * 2, messages: 18 }] },
      { root: "/Users/dev/acme/platform-modules", name: "platform-modules", sessions: [{ id: "s4", title: "Pin the VPC module", updated: Date.now() / 1000 - 86400 * 5, messages: 9 }] },
    ],
    Open: async (root) => ({ status: "open", root, session: scenario === "start" ? "new" : "s1", title: "" }),
    Backlog: async () => (scenario === "start" ? [] : (scenario === "working" ? working : done).map((e) => JSON.stringify(e))),
    Call: async (method, path) => {
      if (path === "/api/info") return JSON.stringify({ root: "/Users/dev/acme/infrastructure", model: "anthropic/claude-opus-5-5", effort: "high", efforts: ["low", "medium", "high", "xhigh", "max"], target: "sandbox", terraform: "terraform 1.13.1", branch: "main", scanners: ["tflint", "trivy"], cost: 0.084, usage: { InputTokens: 31000, CacheReadTokens: 52000, OutputTokens: 2900 }, version: "0.5.0", busy: scenario === "working" });
      if (path === "/api/git") return JSON.stringify({ repo: true, branch: "feat/access-logs", ahead: "ahead 1", files: [{ path: "envs/prod/main.tf", index: "M", worktree: "" }, { path: "modules/logs/main.tf", index: "", worktree: "M" }, { path: "modules/logs/outputs.tf", index: "?", worktree: "?" }] });
      if (path.startsWith("/api/git/diff")) return JSON.stringify({ diff: '--- a/modules/logs/main.tf\n+++ b/modules/logs/main.tf\n@@ -1,3 +1,4 @@\n resource "aws_s3_bucket" "logs" {\n   bucket = "acme-access-logs"\n+  force_destroy = false\n }\n' });
      if (path.startsWith("/api/files")) return JSON.stringify([{ name: "envs", path: "envs", dir: true }, { name: "modules", path: "modules", dir: true }, { name: "README.md", path: "README.md", dir: false, size: 2310 }, { name: "versions.tf", path: "versions.tf", dir: false, size: 214 }]);
      if (path.startsWith("/api/file?")) return JSON.stringify({ path: "versions.tf", content: 'terraform {\n  required_version = ">= 1.6"\n  required_providers {\n    aws = {\n      source  = "hashicorp/aws"\n      version = "~> 6.0"\n    }\n  }\n}\n' });
      if (path === "/api/models") return JSON.stringify([{ model: "anthropic/claude-opus-5-5", name: "Claude Opus 5.5", context_window: 1000000, input_price: 4, output_price: 20 }, { model: "deepseek/deepseek-flash", name: "DeepSeek V4.1 Flash", context_window: 1048576 }]);
      return "";
    },
    TermStart: async () => { setTimeout(() => listeners.term && listeners.term({ id: "t1", data: btoa("dev@mac infrastructure % terraform version\r\nTerraform v1.13.1\r\non darwin_arm64\r\ndev@mac infrastructure % ") }), 100); return "t1"; },
    TermWrite: async () => {}, TermResize: async () => {}, TermClose: async () => {},
    ChooseProject: async () => "", AttachFiles: async () => [], SetTheme: async () => {}, Trust: async () => {}, ChooseModel: async () => {}, SetPref: async () => {}, Reveal: async () => {}, Attention: async () => {},
  };
  window.go = { main: { Desktop } };
  window.runtime = {
    EventsOn: (name, fn) => { listeners[name] = fn; },
    BrowserOpenURL: () => {},
  };
  window.addEventListener("load", () => {
    setTimeout(() => {
      if (scenario === "approval") {
        listeners.terrafy && listeners.terrafy(JSON.stringify({ kind: "approval", id: "a1", tool: "tf_apply", summary: "Apply the saved plan in envs/prod", risk: "dangerous", reasons: ["changes real infrastructure in the account of your credentials", "3 to add, 0 to change, 0 to destroy"], preview: "aws_s3_bucket.logs: create\naws_s3_bucket_versioning.logs: create\naws_s3_bucket_public_access_block.logs: create", always: false }));
      }
      if (scenario === "panel") document.querySelector("#panel-btn").click();
      if (scenario === "git") { document.querySelector("#panel-btn").click(); document.querySelector('#seg [data-tab="git"]').click(); setTimeout(() => document.querySelectorAll("#p-git .git-row")[1].click(), 300); }
      if (scenario === "terminal") document.dispatchEvent(new KeyboardEvent("keydown", { key: "j", metaKey: true }));
      if (scenario === "files") { document.querySelector("#panel-btn").click(); document.querySelector('#seg [data-tab="files"]').click(); setTimeout(() => document.querySelectorAll("#p-files .entry")[3].click(), 200); }
      if (scenario === "expanded") document.querySelector(".turn .work-line").click();
    }, 400);
  });
})();
