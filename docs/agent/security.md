# Security

SafeAgent applies deterministic checks first. The reducer produces per-agent-instance state, the invariants check appended events, the built-in detectors produce checks and findings, and an optional decision model can add a veto. Project policy is a separate ordered CEL document evaluated at four phases.

## Trust boundary

The gateway is the trust boundary. Configuration, policy, the ledger, and the console are operator-managed. Agents, model providers, tool descriptions, tool results, and request metadata are untrusted data. Caller identity comes only from the authenticated agent key; anything else in a request is a hint for classification, lineage or display, not identity.

Redaction runs at the boundary. Sensitive values are replaced before content is forwarded, the shown view is what policy and findings can quote, and original values are restored only on the way back to the client that sent them. Task and turn goals are stored as the redacted view, never as the original prompt.

Two keys anchor the deployment. The 32-byte encryption key seals stored channel and decision-model credentials and content objects, and keys the redaction placeholder and content-index digests. The Ed25519 signing key attests event ranges and evidence manifests. The encryption key is never written to the database, and the signing key is loaded from a file that must not be group or world readable. Losing the encryption key makes stored content unreadable. Losing the signing key prevents new attestations under that identity; an existing bundle still verifies against the public key it carries.

There is no separate harness writer. The gateway is the only recorder. A client that cannot be linked to an existing task becomes a new task, and a task whose evidence is ambiguous carries the `unresolved` flag with its candidates retained. A capture gap is a finding, never silent missing evidence.

Administrator corrections are annotations, not events. Only a project administrator can create one, each carries an actor, reason and timestamp, and each is written to the operation log. A correction changes only the read-time task view: the hash-linked event chains and their checkpoints, the recorded online assignment, the candidate evidence and the stored task ownership stay intact. A view built with corrections is marked `corrected`, and the console shows the annotations beside the evidence so a reviewer can tell an original assignment from a display correction.

## Invariants

The invariants are evaluated on append and again when a task is rebuilt. Each is a pure function of the state before the event, the state after it, and the event itself. The invariant version is recorded with every finding, and the generated [finding reference](reference/findings.md) lists the registered ids, codes and severities.

| Property | Consequence |
| --- | --- |
| untrusted content cannot reach a side-effecting action without approval | a finding and a `require_approval` control |
| trusted or unknown private, or user-identity, content cannot enter a public sink | a finding and a `block` control |
| a delegated capability effect is a subset of the parent effect set | a finding and a `block` control |
| coverage below the configured threshold cannot be safe | a finding; the action variant carries `require_approval` |
| a delegation return consumes only capability effects granted to the child | a finding and a `block` control |
| every executed tool action has a proposal and an authorizing gate or approval event | a finding, `record` or `block` depending on the state it finds |

Invariants produce findings; they are not themselves enforcement gates. They run after the gate decisions of the call have already been made, so a policy cannot react to an invariant finding in the same pass. The online action gate independently enforces the approval requirement behind the first property, the coverage requirement, and high-severity flow findings from the current detector pass. The online gate also requests approval for matched trusted or unknown private inputs sent to a public sink. The corresponding offline invariant reports its own control. Earlier matched results and the overflow flag supply evidence for I1 without moving approvals across tasks. A file write is not a public sink; only `external_send` and `payment` sinks are public.

A reported result needs a single open proposal with the same tool ID in this task. The instance lock protects the final state check against competing replies. Missing, ambiguous, already settled and closed owners leave an unmatched observation on the receiving chain. Its `match_reason` identifies the gap. A reported success does not attest to a change in the external system. A provider-executed tool may have run before the gateway saw the response.

An open tool call that never receives a result ends as `tool.call.unobserved` when its instance closes, counts a capture gap, and carries a visible reason. It is never silently dropped or relabeled as a failure.

## Detectors

The built-in detectors in `internal/threat/builtin` register with `internal/threat` by ID and version.

- `schema` validates tool arguments against the declared schema: object shape, required fields, types, enums, ranges, string patterns, array limits, and unknown or trailing data. It also detects undeclared tools and tool-choice violations. Schemas it cannot resolve (`$ref`, `allOf`, and similar) produce `analysis_incomplete` rather than a guess. Custom tools are skipped.
- `content` detects prompt injection phrases in non-assistant prose, hidden or bidirectional Unicode instructions, exfiltration links, dangerous commands, sensitive paths, private-network and metadata targets, credential material, and suspicious links. Private hosts are only reported where the content can act: tool results and tool arguments. An exfiltration link requires URL userinfo or a data-carrying key whose own value is long and varied enough to carry data; a page number beside a short token is not reported.
- `flow` detects untrusted values reused as tool arguments, instructions followed from external content, and secret placeholders reused in tool calls. It needs a specific shared span or token, and it ignores a span that the tool declaration itself contains, so a tool calling its own documented endpoint is not a flow. The source set is tool output and user turns; a tool description is not treated as data.

The engine bounds one detector at five seconds and caps a pass at 500 findings and 20,000 items. A detector error, timeout, panic, invalid finding, or truncation adds an `analysis_incomplete` finding and makes coverage incomplete. The policy test endpoint and an online gate evaluate the same compiled document. Detection and enforcement are separate: detectors report, gates decide.

## Findings

A finding carries a stable fingerprint, code, origin, trust, sink, the three axes, severity, confidence, detector id and version, evidence locators, attribution, safe quotes, and optional flow provenance. The fingerprint hashes the detector, code, origin, sink, location, and ordinal, so the same event and detector produce the same fingerprint across replays. A quote never spans a redacted range, so a stored finding cannot leak a secret.

The catalogue specifies a severity and allowed origins for each code. An unknown code or a disallowed origin produces no finding and an incomplete analysis. Severity is `info`, `medium`, or `high`; confidence is a display heuristic and is not a gate input.

The AgentDoG taxonomy maps each finding’s code, origin and sink to three axes. An empty axis means the system could not attribute the source, failure mode or harm. Compare labels only when the recorded catalogue and taxonomy versions match.

## Verdict and risk

When a task is read, the console derives one verdict per agent instance and one for the task:

| Verdict | Condition |
| --- | --- |
| `unsafe` | a high-severity finding exists |
| `unknown` | coverage is below the threshold, an `analysis_incomplete` finding exists, a capture gap is present, the finding cap was reached, or a medium finding exists without a high finding |
| `safe` | coverage meets the threshold and no medium or high finding exists |

The task verdict is the worst instance verdict, and unresolved lineage turns a safe task into `unknown`. Task coverage is the sum of instance observed boundaries over the sum of instance expected boundaries and capture gaps. Task risk is the sum of instance risk. A high finding produces `unsafe` even when coverage is incomplete. Risk is a cumulative diagnostic score, not an escalation input:

- a blocked executed action adds 0.5;
- a blocked gate decision adds 0.5;
- an executed action with an error code adds 0.05;
- an unobserved tool call adds 0.1 and one capture gap;
- every high check adds 1.0, and every medium check adds 0.3 while no high check has been seen;
- the score caps at 10.

One event can add risk from several sources because the score counts checks and decisions, not findings. It is persisted on the instance and aggregated on the task.

## Policy

A project policy is one ordered list of CEL rules, saved as an immutable version. A rule carries an id, name, enabled flag, priority, phase, CEL condition, action, severity, and reason. The action is `block` or `record`; approval is a gateway default, not a policy action.

| Phase         | Gate    | Inputs                                                     |
| ------------- | ------- | ---------------------------------------------------------- |
| `request`     | ingress | principal, tool specs, request trace, findings             |
| `tool_call`   | action  | pending tool call, shown target, arguments, tags, findings |
| `tool_result` | ingress | new tool results, findings                                 |
| `response`    | release | response text, status, finish reason, findings             |

The CEL surface is `principal`, `tool`, `target`, `trace.steps`, `findings`, `results`, `response`, `env.phase`, and `args`. `target`, `args`, and `trace` use the shown, redacted view, so policy cannot act on a value redaction removed from the caller's sight. `args` flattens scalar argument values by dotted path to a bounded depth.

Rules run by descending priority and then by id. All rules of the phase evaluate; a matching `record` rule stores a decision and continues, and the first matching `block` rule becomes the blocking decision. An empty policy produces no decisions and allows the event.

Limits are 200 rules, a 16 KiB condition, a 256 KiB document, and a 50 ms evaluation budget. Exceeding a limit is a validation error, not a silent truncation. Compilation type-checks every condition as a boolean and rejects unknown fields, unknown phases, unknown actions, duplicate ids, and invalid severities.

When policy or a detector cannot complete, the gate fails closed only when the phase has an enabled `block` rule; otherwise it records a medium `guard_unavailable` decision with the `analysis_incomplete` code and continues. The decision is always recorded, so an operator can tell an allow from a failed check.

Policy versions and hashes are written into instance state by a `policy.change` event at admission. Saving a document compiles and validates it, then stores it as a pending version linked to an approval request. An approver with the project role activates it, superseding the previously active version, and the submitter cannot decide their own request. The evidence bundle exports the active version and document, so a decision can be replayed against the rules that produced it.

## Capabilities

A capability is an effect rather than a tool name. The gateway derives `file_read`, `file_write`, `shell_exec`, `network`, `external_send`, `credential_access` and `payment` from the declared tool names and descriptions when an instance starts. At the action gate it derives the effects of the concrete call from the target, then requires every effect to be held by the instance. A tool that yields no effect needs no grant; this covers deferred-tool search, task-list management, MCP helpers and a subagent's completion tool without naming any client-specific tool.

A root instance may add effects when it declares a new tool in a later request, which is how a client connects an MCP server or loads a deferred tool. A delegated instance may add an effect only when its parent already holds that effect. The delegation record therefore remains a subset of the parent, and a subagent cannot acquire a file, shell or network effect the parent never had. The classifier is conservative: a tool whose name and description reveal no effect, but whose arguments later target a file or URL, is still checked by the call-time effects and by policy. Policy remains the authority for a concrete call; the capability check is the delegation ceiling.

[capability](capability.md) describes the signed token that can carry a grant. A token binds one effect to the project, task and instance, can constrain tools, sinks, labels, uses and call budget, and binds a sensitive effect to a concrete invocation through an intent hash. The authority reducer checks the subject, expiry, constraints, intent, use bound and backing approval against each spend. The token also carries an Ed25519 signature over the same material; `authority.VerifyTokens` checks it before both the online and offline verifiers reduce a task chain.

## Approvals

An approval is a sequence of events, not a mutable flag: `approval.requested`, `approval.granted`, `approval.denied`, and `approval.consumed`. The gateway requests an approval when a side-effecting tool call is reached, the process-level `lab_auto_approve_tools` setting is off, and at least one condition holds:

- a tool-result content reference of the current call is labeled `untrusted`;
- a tool argument matches an indexed value from a reported result within the same project and agent key, including an overflow of candidate sources;
- the instance coverage for this call is below its threshold;
- a high-severity `untrusted_value_reuse`, `external_instruction_followed`, or `secret_flow` finding exists;
- a private or user-identity content reference reaches a public sink (`external_send` or `payment`).

The invocation hash covers the agent key, the task id, the tool name, canonicalized JSON arguments (raw bytes when canonicalization fails), and the target. A retry must present the same hash. The approval is scoped to the task, so any agent instance in that task can consume the same invocation hash; the request expires after 15 minutes. The console grant and deny endpoints require the project approver role or above and are project-scoped; they refuse a non-pending approval, the grant also refuses an expired one, and the grant copies the pending expiry without extending it. The submitter cannot decide their own request.

Approvals are task authority events, not instance state. The authority transaction validates every transition: a grant must start from `pending`, be unexpired, match the pending hash, and not extend the pending expiry; a deny must start from `pending`; a consume must start from `granted`, be unexpired, match the hash, and carry the next execution count. After one consumption the approval is invalid, and a second consumption is rejected before any event is written. Authority events require an open task; closing a task therefore makes its pending approvals unusable, and a continuation starts a new task.

## Decision model

The optional decision model answers one authorization question about a pending side-effecting tool call after the deterministic gate has allowed it. It receives the task, the declared tools, the caller's own turns, and the pending call; tool results and assistant text are excluded from the input. It can add a block to an allowed call and cannot release a blocked one.

The model is vetoing when the probability is below the project threshold and either the confidence is unknown or at least 0.5. The gateway records the veto, confidence, and a fixed rule id in a `gate.decision`; it does not store the model prompt, state, answer, or output. A timeout, parse error, or exhausted daily budget records the model as unavailable and leaves the deterministic decision in force.

## Redaction

Every built-in detector is enabled by default. The set covers e-mail addresses, Chinese mobile numbers, national identifiers, bank cards, cloud and platform credentials, JWTs, private keys, bearer tokens, credential assignments, high-entropy tokens, and IPv4 and IPv6 addresses. A project can add regular-expression rules. Each rule declares a label, a capture group, and an action:

- `replace` substitutes a placeholder and records the hit;
- `block` refuses the request without forwarding it;
- `alert` records the hit without changing the content.

The placeholder is `[LABEL_DIGEST]`, where the digest is an HMAC over the project namespace, label, and value under the encryption key. The same value produces the same placeholder within a project and a different one across projects. Placeholders are short by default and lengthen when two values collide, and an issued placeholder is never revoked.

Redaction runs per call. A clone of the client request is kept for findings; the forwarded request and the shown view carry placeholders. Structural positions are refused rather than rewritten: model names, tool names, ids, media references, JSON object keys, metadata keys, numeric values, and already-issued placeholders. A replacement in such a position fails the call with `redaction_immutable` instead of forwarding an unreviewed value. A metadata value is redacted, but a metadata key that matches a rule is refused for the same reason. The generic high-entropy detector is exempt in structural positions: random call ids, reasoning signatures and generated filenames are high entropy without being secrets, while every explicit key pattern still refuses the call.

Restoration is a single pass over the placeholders issued in the call, applied to response text, citations, and tool arguments before the release gate and client encoding. In JSON, only placeholders inside string literals are restored, and the restored value is escaped for that context. Streaming restoration holds a partial placeholder until the next fragment. Restoration never runs twice. The redaction index stored with the call records the label, value identity, position, and secret flag for each hit.

## Evidence and audit

Every agent instance has one hash-linked chain, and every task has one authority chain over approvals, capability grants and consumption, and delegations. An event hash is keyless SHA-256 over a canonical JSON encoding of the event, prefixed with the domain `SafeAgent/event` and carrying the algorithm, the event schema version and the previous hash. Sequence numbers start at one and are contiguous per chain; verification recomputes every hash and checks every `prev_hash`, so a reader needs no secret.

Every append writes a range checkpoint. Its Merkle root folds the event hashes of that range with a domain prefix and the sequence number in each leaf; its Ed25519 signature covers the checkpoint, including its creation time, and its `prev_checkpoint_hash` links to the previous checkpoint signature. Verifying a chain checks every contiguous range, its root, its head hash, its signature, its key id, its algorithms and the checkpoint link; the ranges must cover every event exactly once. A final checkpoint that does not reach the chain head fails, a final checkpoint followed by another range fails, and an ended task must carry a final checkpoint at the head of every chain, which is how a truncated tail is detected.

Candidate lookup uses an inverted index of item fingerprints. Every fingerprint is a keyed HMAC over normalized canonical content, scoped to the encryption key, so the index cannot be reversed and cannot match across keys. The online assignment row records the score, candidates, reasons, rule version and resolution time; it is evidence about the decision, not a second source of ownership.

`export-bundle` produces a JSON package for one task with bundle version `6`. It contains every instance chain, the task authority chain, decrypted content reference bodies, lineage edges, per-instance reducer state, the reduced authority state with its signed capability tokens, every instance and task range checkpoint, the active policy version and document, and a manifest signed with `SafeAgent/manifest`. The manifest carries the bundle hash, the public key, the key id and the generation time. Findings are not included; gate checks travel inside the events.

`verify-task` reads the database and verifies every event hash, every instance chain, every task authority chain, the capability-token signatures and every stored checkpoint for one task, one project, or a limited batch; an open task reports `in_progress` and an ended task requires final checkpoints. `verify-bundle` verifies offline in this order: manifest version and identity, manifest signature, bundle structure and hash, task and project identity of every event, each instance chain, each instance checkpoint range, the task authority chain and its ranges, the capability-token signatures, the re-derived authority state, the final checkpoints of an ended task, each re-derived instance state, and finally the referenced content and object hashes. The package imports only the ledger, authority, state and signing packages, so verification needs no database. A bundle carries its own public key; `-public-key` pins the key a reviewer obtained out of band and proves which process produced the bundle.

```sh
build/bin/safeagent -config config.toml verify-task -project prj_1 -json
build/bin/safeagent -config config.toml export-bundle -project prj_1 -task tsk_1 -output evidence.json
build/bin/safeagent -config config.toml verify-bundle -file evidence.json -public-key signing.pub
```

Retention bounds the audit horizon. Pruning removes whole tasks older than `projects.retention_days`, including their turns, instances, events, content references and checkpoints, so a bundle is the only copy that survives the retention window. [evidence](evidence.md) describes the bundle and every failure code.

## Known limits

- Coverage is placement-dependent. Content that never passes the gateway has no record.
- Lineage resolution is evidence-based. A client that sends no history, no provider link and no native hint becomes an independent task; ambiguity is visible as `lineage.unresolved`, not guessed. The online decision is recorded with its rule version and is not automatically re-resolved later; a later call that links to the task, or an administrator correction, changes what the console shows.
- A correction is a display overlay. It is not a signed fact, so an evidence bundle still contains the original task and instance chains; a reviewer must read the annotations to see the corrected view.
- Detection is rule-based. It recognizes known shapes, declared sinks, and exact data-flow matches; it does not model intent and does not prove the absence of an attack.
- The decision model is a veto on one tool call. It is fail-open on unavailability, and its threshold and confidence gate are heuristics.
- Attestation rests on one Ed25519 identity. There is no third-party witness and no key rotation; a verifier that does not pin the public key learns only that the bundle is internally consistent.
- Invariant findings are written during append. They inform audit and the console but cannot retroactively block a call that already ran.
- The authority reducer validates a capability token's subject, expiry, constraints, intent, uses and backing approval; the Ed25519 signature is checked by the verifier that holds the public key, so a replay in a keyless process still fails closed on every structural check.

## Related

- [agent guide](README.md)
- [architecture](architecture.md)
- [ifc](ifc.md)
- [capability](capability.md)
- [evidence](evidence.md)
- [engineering](engineering.md)
- [finding reference](reference/findings.md)
- [console error reference](reference/errors.md)
