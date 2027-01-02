#!/bin/sh
# Explores the interface for a time, such as 1m. Fails when a rule of
# i5.spec.ts does not hold, and says where the trace is.
set -e
here=$(cd "$(dirname "$0")" && pwd)
ISSUES_DIR=$(mktemp -d)
PATH=$ISSUES_DIR:$PATH
EDITOR=$ISSUES_DIR/editor
traces=$(mktemp -d)
export ISSUES_DIR PATH EDITOR
# An agent that runs this is not who presses the keys.
unset AI_AGENT CLAUDECODE CURSOR_AGENT CODEX_SANDBOX GEMINI_CLI VISUAL
(cd "$here/.." && go build -o "$ISSUES_DIR/i5" ./cmd/i5)
git init --quiet "$ISSUES_DIR/mem1"
printf '#!/bin/sh\necho "Edited at $(date +%%T)" >"$1"\n' >"$EDITOR"
chmod +x "$EDITOR"
trap 'kill $(sed -n "s/.*started pid=//p" "$ISSUES_DIR/daemon.log" | tail -1); rm -rf "$ISSUES_DIR"' EXIT
${BOMBADIL:-npx --yes @antithesishq/bombadil@0.9.0} terminal fuzz --exit-on-violation \
	--time-limit-fuzz "${1:-1m}" --time-limit-run 10s --quiescence-timeout-ms 80 --columns 80 --rows 40 \
	--output-path "$traces/run.bin" --specification "$here/i5.spec.ts" -- "$here/session.sh"
rm -r "$traces"
