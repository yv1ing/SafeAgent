#!/bin/sh
# Session chats live in the container home; --resume takes the id from the first turn's init event
# and both turns run with the write tools enabled.
gemini -p "$(cat prompt1.txt)" -m __MODEL__ --approval-mode=yolo --output-format stream-json \
  > first.jsonl 2> first.err
echo $? > first.status
SESSION=$(jq -r 'select(.type == "init") | .session_id' first.jsonl 2>/dev/null | head -1)
gemini -p "$(cat prompt2.txt)" -m __MODEL__ --resume "$SESSION" --approval-mode=yolo \
  --output-format stream-json > second.jsonl 2> second.err
echo $? > second.status
exit 0
