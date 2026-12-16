# Terrafy Desktop (beta)

Terrafy's graphical interface as an app: a native window (the system's web view, WKWebView on macOS) around the same
agent, tools, quality gate and configuration as the `terrafy` command, which stays as it is. Nothing listens on the
network: the window calls the session in process and receives its events. Projects, conversations, the model, memory
and standards are the ones the terminal uses (`~/.terrafy`), so a conversation started in one can be continued in the
other.

## What it has

- **Sidebar**: New conversation (⌘N), Search (⌘K) over conversations, projects and actions, Open project (⌘O), every
  project opened before with its conversations, newest first, and Settings (⌘,).
- **Conversation**: your message, then what the agent says and does. While it works, a Working line follows the latest
  step; when the turn ends, the steps fold under *Worked for…* and the answer follows. Steps open to show their diffs,
  plans with their blast radius, command output and the quality gate's stages. A turn ends with chips for the files it
  changed and for the gate's verdict.
- **Side panel**: Changes (every file with its diff, and Undo last turn, which puts back what the last turn changed and
  tells the agent), Gate (the last run's stages and details), Files (the project's tree and a preview with line
  numbers; state files stay out), Git (the branch, staged and unstaged files with their diffs, stage and unstage,
  and commits with your Git configuration, signing and hooks), Tasks (the agent's task list) and Session (model,
  Terraform, cost, tokens).
- **Terminal** (⌘J): your login shell in the project, in a drawer under the conversation, with tabs; its output stays
  in the window and never goes to the model. Built on xterm.js (MIT, `internal/gui/static/vendor`).
- **Approvals and questions** as sheets: risk, reasons and a preview; `Y`, `A` and `N` answer.
- **Composer**: Enter sends, Shift+Enter starts a new line, Esc stops a turn. `+` attaches files (a diagram becomes
  code, a plan or a policy becomes context); the branch, where applies go, and the model with its reasoning effort
  are beside it.
- **Models**: there is no default model; the picker lists every model of every provider with a key and of every local
  server that runs.
- Dark and light appearance, or as the system is set.

## Build

Needs Go and cgo; on Linux also the GTK 3 and WebKitGTK 4.1 development packages.

```sh
cd desktop
./build.sh            # macOS: build/Terrafy.app; Linux: build/bin/terrafy-desktop
open build/Terrafy.app --args ~/code/infrastructure   # optional: a project to open
```

`build.sh` builds with the Wails build tags (`desktop,production`) directly with `go build`; the Wails CLI is not
needed. The interface's files live in `internal/gui/static` and are embedded.

## Interface checks

`desktop/uitest/shoot.sh` opens the interface in a headless Chrome with a stand-in for the app's Go side and takes a
screenshot of each scripted state (start, a turn that runs, a finished turn, its steps opened, the side panel, an
approval, light appearance): `bash desktop/uitest/shoot.sh /tmp/shots`.
