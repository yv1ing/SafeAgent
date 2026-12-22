# Information flow

A label records the integrity, confidentiality, taints and provenance of a content reference. The gateway assigns it at observation time; the reducer retains integrity, confidentiality and taint for later gate decisions, while provenance remains on the content reference and its event label.

## Labels

A label is three facts plus provenance.

| Dimension       | Values                                                     |
| --------------- | ---------------------------------------------------------- |
| integrity       | `trusted`, `unknown`, `untrusted`                          |
| confidentiality | `public`, `private`, `user_identity`, `secret`             |
| taint           | `instruction`, `credential`, `personal`, `secret`, `exfil` |

Integrity ranks `untrusted` above `unknown` above `trusted`. Confidentiality ranks `secret` above `user_identity` above `private` above `public`. A higher rank is more restrictive. `ifc.Valid` rejects any value outside these sets, and the append path calls it for every content reference and label reference, so a typo cannot widen the lattice silently at the write boundary. A reference may carry no label at all; a half-written or unknown label is refused.

Taint names the reason a value must stay data: `instruction` explains untrusted text, `credential`, `personal`, `secret` and `exfil` name the material that must not cross a boundary. Taint is sticky: a join keeps every taint from both sides.

Provenance records where the value came from: an origin label, the content references a join consumed, the call and instance that observed it, and a derivation depth. Provenance is never discarded from content references or event labels.

## Join

`ifc.Join` is the least upper bound. The result is at least as untrusted as the most untrusted input, at least as confidential as the most confidential input, and carries the union of both taints and source references. Two contents joined into a context therefore inherit the worse of each dimension; a context cannot launder an untrusted tool result by mixing it with a trusted prompt.

Labels only move upward. The gateway has no operation that lowers one, so a value that entered as untrusted or private stays that way for the life of the task; an approval authorizes one action against a labeled value rather than rewriting its label. This keeps the label a fact about the content rather than a decision that can be revisited.

## Tool proposals and earlier results

The recorder joins the labels of complete observed text parts of at least eight bytes that occur in the current argument or target. Other newly observed tool outputs remain possible control inputs. The context edge lets a reviewer see that distinction even when both paths require approval. The argument itself receives its own content reference on the proposal event.

`lineage.ValueKeys` also looks for repeated values outside the current context. It reads plain text or string values in JSON objects and arrays, ignoring JSON property names. It keeps spans between 16 and 512 bytes with an ASCII letter and either a slash, an at sign or at least four digits. The argument pass ignores spans already in the tool description. Identifiers minted by the gateway itself, such as `act_tool_`, `evt_` and `cnt_` keys, are not indexed: a repeated record key is bookkeeping the gateway wrote, not a value observed on the wire. Each key is a domain-separated HMAC over project, agent key and span. The GIN index on matched tool results holds digests. Equal values are linkable within the scope. The algorithm misses short IDs, numeric fields, paraphrases and transformed values.

The pass examines at most 1 MiB and keeps at most 32 distinct keys per input. A partial scan sets `value_index_partial`. Only already reported results from the same call or results preceding its admission can match. Up to eight source results are retained in the proposal, each with task, action, event and content IDs. More matches set `result_overflow` and omit individual links. Rebuild reads the recorded matches instead of querying today's index. A repeated identifier can also come from a shared default or a user, so a match alone cannot establish provenance or transfer labels between chains.

## Provenance spans

The gateway observes requests and responses. It cannot see how the model derived an argument. `ifc.Spans` extracts distinctive substrings such as URLs, hosts, paths, email addresses and identifiers containing letters and digits or a separator. The flow detector looks for these spans in the arguments of side-effecting calls in the current trace.

The built-in `flow` detector collects user turns and tool output as sources, then requires a specific span of at least twelve characters. It ignores any span the tool declaration itself contains, so a tool calling its own documented endpoint is not reported. A matched span is recorded with its source, sink and confidence, and the finding carries the label origin of the source. When comparison reaches its bound, the detector emits `analysis_incomplete` instead of silently returning a partial result.

Because the match is textual, a model that rewrites a value beyond recognition breaks the proof; the finding is then absent rather than guessed. This is a deliberate limit of a gateway that does not run inside the model, and it is why the label and approval gates do not depend on the flow detector.

## Where labels live

| Place | What it stores |
| --- | --- |
| `content_refs` | integrity, confidentiality, provenance and taint |
| `agent_events` payloads | `LabelRef` entries per content reference for observed content, assembled context and delegation |
| `agent_instance_states.state` | the reducer's label map keyed by content reference |
| evidence bundle `content` | the same label fields for every referenced content object |

Labels belong to references, not objects. Identical bytes observed at two boundaries keep independent labels, so a trusted read cannot relabel an untrusted result that happens to contain the same text. The object carries no task or instance owner; retention and evidence resolve through references.

The pipeline derives labels from item kind and role. A tool result is `untrusted/private` and carries the `instruction` taint; a user turn is `trusted/user_identity`; system, developer and assistant text is `trusted/private`; a tool call is `trusted/public`; anything else is `unknown/private`. A non-public value also carries the `personal` taint. Redaction does not change the reference label; each hit records a secret flag so the flow detector can tell a credential placeholder from an e-mail placeholder.

## Gates and invariants

The action gate reads the instance label map. The first invariant fires when an action with a side effect consumed a reference whose integrity is `untrusted` and no valid approval exists. The second fires when a public sink consumed a `private`, `user_identity` or `secret` reference whose integrity is not `untrusted`. The same labels feed the policy view, where a rule can inspect findings and the shown target but never an unredacted original.

A file write is not a public sink; only `external_send` and `payment` are public. That distinction keeps a private value written to disk from being treated like a value sent to an external destination.

## Failure modes

- An unknown integrity or confidentiality value is rejected by `ifc.Valid`; it is never persisted as an implicit widening.
- A label is never lowered. A task that needs to publish private content must obtain an approval for the specific action; the label stays private so a second action is judged on its own.
- Opaque content, such as media or a provider-native object, has a label and an `assurance=opaque` reference but no body. A verifier accepts it without content bytes; it still proves the boundary and the label.
- A value that crosses a boundary the observation trace cannot see has no proven derivation. The flow detector then reports only a specific shared span; a common word does not relate two values.
- The flow detector does not treat a tool description as a data source. A tool declaration is attacker-influenced, but it is also the client's own description of the tool, and using it as data produced a finding for every call the tool made to its documented endpoint.

## Code entry points

| Concern | Entry point |
| --- | --- |
| lattice, join, validity | [internal/ifc/label.go](../../internal/ifc/label.go) |
| provenance spans | [internal/ifc/spans.go](../../internal/ifc/spans.go) |
| label attachment at observation | [internal/pipeline/recorder_content.go](../../internal/pipeline/recorder_content.go) and `Recorder.LabelFor` |
| instance label state | [internal/state/state_reduce.go](../../internal/state/state_reduce.go) |
| label-driven findings | [internal/threat/invariants.go](../../internal/threat/invariants.go) and [internal/threat/builtin/flow.go](../../internal/threat/builtin/flow.go) |
| content reference persistence | [internal/storage/repository/append.go](../../internal/storage/repository/append.go) |
| bundle label fields | [internal/evidence/evidence.go](../../internal/evidence/evidence.go) |

## Related

- [agent guide](README.md)
- [architecture](architecture.md)
- [security](security.md)
- [capability](capability.md)
- [evidence](evidence.md)
