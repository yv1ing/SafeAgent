#!/bin/sh
# Two headless turns that both use file tools. The session transcript lives in the container home,
# so the resumed turn sees the note written by the first turn and the tool result it produced.
claude --output-format stream-json --verbose --model __MODEL__ --max-turns 8 \
  --allowedTools Read,Write,Bash --session-id __SESSION_ID__ -p "$(cat prompt1.txt)" \
  > first.jsonl 2> first.err
echo $? > first.status
claude --output-format stream-json --verbose --model __MODEL__ --max-turns 8 \
  --allowedTools Read,Write,Bash --resume __SESSION_ID__ -p "$(cat prompt2.txt)" \
  > second.jsonl 2> second.err
echo $? > second.status
exit 0
