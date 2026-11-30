#!/bin/sh
# An explicit session file under the mounted workspace is created by the first turn and resumed by
# the second, independent of the container home.
pi --mode json --provider safeagent --model __MODEL__ --api-key "$SAFEAGENT_KEY" \
  --session "$PWD/session.jsonl" --tools read,write "$(cat prompt1.txt)" \
  < /dev/null > first.jsonl 2> first.err
echo $? > first.status
pi --mode json --provider safeagent --model __MODEL__ --api-key "$SAFEAGENT_KEY" \
  --session "$PWD/session.jsonl" --tools read,write "$(cat prompt2.txt)" \
  < /dev/null > second.jsonl 2> second.err
echo $? > second.status
exit 0
