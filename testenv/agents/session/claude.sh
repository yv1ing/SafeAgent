#!/bin/sh
# Two headless turns in one container: the session transcript lives in the container home, so both
# turns share it; --session-id and --resume make the continuation explicit.
claude --output-format stream-json --verbose --model __MODEL__ --max-turns 4 \
  --session-id __SESSION_ID__ -p "$(cat prompt1.txt)" > first.jsonl 2> first.err
echo $? > first.status
claude --output-format stream-json --verbose --model __MODEL__ --max-turns 4 \
  --resume __SESSION_ID__ -p "$(cat prompt2.txt)" > second.jsonl 2> second.err
echo $? > second.status
exit 0
