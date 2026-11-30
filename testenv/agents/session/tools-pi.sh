#!/bin/sh
# An explicit session file under the mounted workspace carries the note and tool results between
# turns; the write and shell tools are enabled on both turns.
pi --mode json --provider safeagent --model __MODEL__ --api-key "$SAFEAGENT_KEY" \
  --session "$PWD/session.jsonl" --tools read,write,bash "$(cat prompt1.txt)" \
  < /dev/null > first.jsonl 2> first.err
echo $? > first.status
pi --mode json --provider safeagent --model __MODEL__ --api-key "$SAFEAGENT_KEY" \
  --session "$PWD/session.jsonl" --tools read,write,bash "$(cat prompt2.txt)" \
  < /dev/null > second.jsonl 2> second.err
echo $? > second.status
exit 0
