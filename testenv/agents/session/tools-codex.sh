#!/bin/sh
# The rollout is written to the container CODEX_HOME, so the resume turn sees the note and the
# tool result from the first turn.
codex exec --json --skip-git-repo-check -C . -m __MODEL__ "$(cat prompt1.txt)" \
  > first.jsonl 2> first.err
echo $? > first.status
THREAD=$(jq -r 'select(.type == "thread.started") | .thread_id' first.jsonl 2>/dev/null | head -1)
codex exec resume "$THREAD" --json --skip-git-repo-check -m __MODEL__ "$(cat prompt2.txt)" \
  > second.jsonl 2> second.err
echo $? > second.status
exit 0
