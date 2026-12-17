#!/usr/bin/env bash
# sandbox.sh <name> <command...> runs another coding agent for `terrafy eval`
# in the current directory (the task's workspace):
#
# - with a fresh home of its own per run, so no configuration, memory or
#   login of the user's installation reaches it and runs do not share state;
# - without API keys other than those named in EVAL_AGENT_KEYS (default
#   DEEPSEEK_API_KEY) and without GitHub tokens;
# - on macOS in a sandbox (agent.sb) that allows writes only to temporary
#   folders, its home and the Terraform plugin cache, and no reading of
#   cloud credentials or the user's agent configurations.
set -euo pipefail
name="$1"
shift
here="$(cd "$(dirname "$0")" && pwd)"
real_home="$HOME"
homes="${EVAL_AGENT_HOMES:-${TMPDIR:-/tmp}/terrafy-eval-agents}"
agent_home="$homes/$name/$(basename "$PWD")"
tf_cache="${TF_PLUGIN_CACHE_DIR:-$real_home/.terrafy/cache/plugins}"
mkdir -p "$agent_home" "$tf_cache"

keep=" ${EVAL_AGENT_KEYS:-DEEPSEEK_API_KEY} "
for v in $(compgen -e); do
  case "$v" in
  *_API_KEY)
    case "$keep" in *" $v "*) ;; *) unset "$v" ;; esac
    ;;
  GH_TOKEN | GITHUB_TOKEN) unset "$v" ;;
  esac
done

export HOME="$agent_home"
export XDG_CONFIG_HOME="$agent_home/.config" XDG_DATA_HOME="$agent_home/.local/share"
export XDG_CACHE_HOME="$agent_home/.cache" XDG_STATE_HOME="$agent_home/.local/state"
export TF_PLUGIN_CACHE_DIR="$tf_cache" TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE=1 CHECKPOINT_DISABLE=1

if command -v sandbox-exec >/dev/null 2>&1; then
  exec sandbox-exec -f "$here/agent.sb" -D AGENT_HOME="$agent_home" -D WORKSPACE="$PWD" \
    -D TF_CACHE="$tf_cache" -D REAL_HOME="$real_home" "$@"
fi
exec "$@"
