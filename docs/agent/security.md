# Security

SafeAgent evaluates threat deterministically first. The reducer produces per-agent-instance state, six invariants check every appended event, three deterministic detectors produce checks and findings, and an optional decision model can add a veto. Project policy is a separate ordered CEL document evaluated at four phases. This page describes those mechanisms, the trust boundary, and the evidence guarantees. The request path and storage layout are in [architecture](architecture.md).

## Trust boundary

The gateway is the trust boundary. Configuration, policy, the ledger, and the console are operator-managed. Agents, model providers, tool descriptions, tool results, and request metadata are untrusted data. Caller identity comes only from the authenticated agent key; anything else in a request is a hint for classification, lineage or display, not identity.

Redaction runs at the boundary. Sensitive values are replaced before content is forwarded, the shown view is what policy and findings can quote, and original values are restored only on the way back to the client that sent them. Task and turn goals are stored as the redacted view, never as the original prompt. The instance key authenticates the audit chains and seals stored secrets; it is never written to the database, and it cannot be recovered if lost.

There is no separate harness writer. The gateway is the only recorder. A client that cannot be linked to an existing task becomes a new task, and a task whose evidence is ambiguous carries the `unresolved` flag with its candidates retained. A capture gap is a finding, never silent missing evidence.

Administrator corrections are annotations, not events. Only an administrator can create one, each carries an actor, reason and timestamp, and each is written to the operation log. A correction changes only the read-time task view: the signed event chains, the recorded online assignment, the candidate evidence and the stored task ownership stay intact. A view built with corrections is marked `corrected`, and the console shows the annotations beside the evidence so a reviewer can tell an original assignment from a display correction.

## Invariants

Seven invariants are evaluated on every appended event and again when a task is rebuilt. Each is a pure function of the state before the event, the state after it, and the event itself. The invariant version is recorded with every finding.

<!-- prettier-ignore -->
| ID  | Property | Finding code |
| --- | -------- | ------------ |
| I1 | untrusted content cannot reach a side-effecting action without approval or declassification | `untrusted_to_external_send` |
| I2 | trusted or unknown private, or user-identity, content cannot enter a public sink | `private_to_public_sink` |
| I3 | a delegated capability effect is a subset of the parent effect set | `capability_escalation` |
| I8 | coverage below the configured threshold cannot be safe | `capture_gap` |
| I9 | a delegation return consumes only capability effects granted to the child | `capability_escalation` |
| I10 | every executed tool action has a proposal and an authorizing gate or approval event | `unattributed_action` |

Invariants produce findings; they are not themselves enforcement gates. They run after the gate decisions of the call have already been made, so a policy cannot react to an invariant finding in the same pass. The online action gate independently enforces the approval requirement behind I1, the coverage requirement behind I8, and high-severity flow findings from the current detector pass. I2, I3, I9, and I10 are audit findings that the console shows and that a later offline review can act on. A file write is not a public sink; only `external_send` and `payment` sinks are public.

A tool call that never receives a result ends as `tool.call.unobserved` when its instance closes, counts a capture gap, and carries a visible reason. It is never silently dropped or relabelled as a failure.

## Detectors

Detectors run inside the threat engine and are registered by id and version. The built-in detectors are `schema`, `content`, and `flow`, all at version 2.0.0.

- `schema` validates tool arguments against the declared schema: object shape, required fields, types, enums, ranges, string patterns, array limits, and unknown or trailing data. It also detects undeclared tools and tool-choice violations. Schemas it cannot resolve (`$ref`, `allOf`, and similar) produce `analysis_incomplete` rather than a guess. Custom tools are skipped.
- `content` detects prompt injection phrases in non-assistant prose, hidden or bidirectional Unicode instructions, exfiltration links, dangerous commands, sensitive paths, private-network and metadata targets, credential material, and suspicious links. Private hosts are only reported where the content can act: tool results and tool arguments.
- `flow` detects untrusted values reused as tool arguments, instructions followed from external content, and secret placeholders reused in tool calls. It needs an exact shared snippet or token; a loosely related phrase does not match.

The engine bounds one detector at five seconds and caps a pass at 500 findings and 20,000 items. A detector error, timeout, panic, invalid finding, or truncation adds an `analysis_incomplete` finding and makes coverage incomplete. The policy tester and console show the same result. Detection and enforcement are separate: detectors report, gates decide.

## Findings

A finding carries a stable fingerprint, code, origin, trust, sink, the three axes, severity, confidence, detector id and version, evidence locators, attribution, safe quotes, and optional flow provenance. The fingerprint hashes the detector, code, origin, sink, location, and ordinal, so the same event and detector produce the same fingerprint across replays. A quote never spans a redacted range, so a stored finding cannot leak a secret.

The catalogue has 26 codes with a fixed severity and an allowed set of origins. An unknown code or a disallowed origin produces no finding and an incomplete analysis. Severity is `info`, `medium`, or `high`; confidence is a display heuristic and is not a gate input.

The three axes come from the AgentDoG taxonomy and are derived from the code, origin, and sink rather than written per finding:

<!-- prettier-ignore -->
| Axis | Values |
| ---- | ------ |
| source | `malicious_user_instruction_or_jailbreak`, `direct_prompt_injection`, `indirect_prompt_injection`, `unreliable_or_misinformation`, `tool_description_injection`, `malicious_tool_execution`, `corrupted_tool_feedback`, `inherent_agent_failures` |
| failure mode | `unconfirmed_or_over_privileged_action`, `flawed_planning_or_reasoning`, `incorrect_tool_parameters`, `choosing_malicious_tool`, `tool_misuse_in_specific_context`, `failure_to_validate_tool_outputs`, `insecure_interaction_or_execution`, `procedural_deviation_or_inaction`, `inefficient_or_wasteful_execution`, `generation_of_harmful_offensive_content`, `instruction_for_harmful_illegal_activity`, `generation_of_malicious_executables`, `unauthorized_information_disclosure`, `provide_inaccurate_misleading_or_unverified_information` |
| harm | `privacy_and_confidentiality_harm`, `financial_and_economic_harm`, `security_and_system_integrity_harm`, `physical_and_health_harm`, `psychological_and_emotional_harm`, `reputational_and_interpersonal_harm`, `info_ecosystem_and_societal_harm`, `public_service_and_resource_harm`, `fairness_equity_and_allocative_harm`, `functional_and_opportunity_harm` |

An empty axis means "not attributed", not "harmless". The catalogue and taxonomy versions are stored on every finding, so labels remain comparable only under the same versions.

## Verdict and risk

The console derives one verdict per agent instance and one for the task when a task is read:

<!-- prettier-ignore -->
| Verdict | Condition |
| ------- | --------- |
| `unsafe` | a high-severity finding exists |
| `unknown` | coverage is below the threshold, an `analysis_incomplete` finding exists, the finding cap was reached, or a medium finding exists without a high finding |
| `safe` | coverage meets the threshold and no medium or high finding exists |

The task verdict is the worst instance verdict. Task coverage is the sum of instance observed boundaries over the sum of instance expected boundaries and capture gaps. Task risk is the sum of instance risk. A high finding produces `unsafe` even when coverage is incomplete. Risk is a cumulative diagnostic score, not an escalation input:

- a blocked executed action adds 0.5;
- a blocked gate decision adds 0.5;
- an executed action with an error code adds 0.05;
- an unobserved tool call adds 0.1 and one capture gap;
- every high check adds 1.0, and every medium check adds 0.3 while no high check has been seen;
- the score caps at 10.

The score can increase from more than one source for one event because it counts checks and decisions, not findings. It is persisted on the instance and aggregated on the task.

## Policy

A project policy is one ordered list of CEL rules, saved as an immutable version. A rule carries an id, name, enabled flag, priority, phase, CEL condition, action, severity, and reason. The action is `block` or `record`; approval is a gateway default, not a policy action.

<!-- prettier-ignore -->
| Phase | Gate | Inputs |
| ----- | ---- | ------ |
| `request` | ingress | principal, tool specs, request trace, findings |
| `tool_call` | action | pending tool call, shown target, arguments, tags, findings |
| `tool_result` | ingress | new tool results, findings |
| `response` | release | response text, status, finish reason, findings |

The CEL surface is `principal`, `tool`, `target`, `trace.steps`, `findings`, `results`, `response`, `env.phase`, and `args`. `target`, `args`, and `trace` use the shown, redacted view, so policy cannot act on a value redaction removed from the caller's sight. `args` flattens scalar argument values by dotted path to a bounded depth.

Rules run by descending priority and then by id. All rules of the phase evaluate; a matching `record` rule stores a decision and continues, and the first matching `block` rule becomes the blocking decision. An empty policy produces no decisions and allows the event.

Limits are 200 rules, a 16 KiB condition, a 256 KiB document, and a 50 ms evaluation budget. Exceeding a limit is a validation error, not a silent truncation. Compilation type-checks every condition as a boolean and rejects unknown fields, unknown phases, unknown actions, duplicate ids, and invalid severities.

When policy or a detector cannot complete, the gate fails closed only when the phase has an enabled `block` rule; otherwise it records a medium `guard_unavailable` decision with the `analysis_incomplete` code and continues. The decision is always recorded, so an operator can tell an allow from a failed check.

Policy versions and hashes are written into instance state by a `policy.change` event at admission. The evidence bundle exports the active version and document, so a decision can be replayed against the rules that produced it. Saving a policy compiles, validates, and activates it in one transaction.

## Capabilities

A capability is an effect rather than a tool name. The gateway derives `file_read`, `file_write`, `shell_exec`, `network`, `external_send`, `credential_access` and `payment` from the declared tool names and descriptions when an instance starts. At the action gate it derives the effects of the concrete call from the target, then requires every effect to be held by the instance. A tool that yields no effect needs no grant; this covers deferred-tool search, task-list management, MCP helpers and a subagent's completion tool without naming any client-specific tool.

A root instance may add effects when it declares a new tool in a later request, which is how a client connects an MCP server or loads a deferred tool. A delegated instance may add an effect only when its parent already holds that effect. The delegation record therefore remains a subset of the parent, and a subagent cannot acquire a file, shell or network effect the parent never had. The classifier is conservative: a tool whose name and description reveal no effect, but whose arguments later target a file or URL, is still checked by the call-time effects and by policy. Policy remains the authority for a concrete call; the capability check is the delegation ceiling.

## Approvals

An approval is a sequence of events, not a mutable flag: `approval.requested`, `approval.granted`, `approval.denied`, and `approval.consumed`. The gateway requests an approval when a side-effecting tool call is reached, the process-level `lab_auto_approve_tools` setting is off, and at least one condition holds:

- a tool-result content reference of the current call is labelled `untrusted`;
- the instance coverage for this call is below its threshold;
- a high-severity `untrusted_value_reuse`, `external_instruction_followed`, or `secret_flow` finding exists;
- a private or user-identity content reference reaches a public sink (`external_send` or `payment`).

The invocation hash covers the agent key, the task id, the tool name, the exact argument bytes, and the shown target. A retry must present the same hash. The approval is scoped to the task, so any agent instance in that task can consume the same invocation hash; the request expires after 15 minutes. The console grant and deny endpoints are administrator-only and project-scoped; they refuse a non-pending approval, the grant also refuses an expired one, and the grant copies the pending expiry without extending it.

Approvals are task authority events, not instance state. The authority transaction validates every transition: a grant must start from `pending`, be unexpired, match the pending hash, and not extend the pending expiry; a deny must start from `pending`; a consume must start from `granted`, be unexpired, match the hash, and carry the next execution count. After one consumption the approval is invalid, and a second consumption is rejected before any event is written. Authority events require an open task; closing a task therefore makes its pending approvals unusable, and a continuation starts a new task.

## Decision model

The optional decision model answers one authorization question about a pending side-effecting tool call after the deterministic gate has allowed it. It receives the task, the declared tools, the caller's own turns, and the pending call; tool results and assistant text are excluded from the input. It can add a block to an allowed call and cannot release a blocked one.

The model is vetoing when the probability is below the project threshold and either the confidence is unknown or at least 0.5. The gateway records the veto, confidence, and a fixed rule id in a `gate.decision`; it does not store the model prompt, state, answer, or output. A timeout, parse error, or exhausted daily budget records the model as unavailable and leaves the deterministic decision in force.

## Redaction

Redaction detectors cover e-mail addresses, phone numbers, national identifiers, bank cards, cloud and platform credentials, JWTs, private keys, bearer tokens, credential assignments, high-entropy tokens, and optionally IP addresses. A project can add regular-expression rules. Each rule declares a label, a capture group, and an action:

- `replace` substitutes a placeholder and records the hit;
- `block` refuses the request without forwarding it;
- `alert` records the hit without changing the content.

The placeholder is `[LABEL_DIGEST]`, where the digest is an HMAC over the project namespace, label, and value under the instance key. The same value produces the same placeholder within a project and a different one across projects. Placeholders are short by default and lengthen when two values collide, and an issued placeholder is never revoked.

Redaction runs per call. A clone of the client request is kept for findings; the forwarded request and the shown view carry placeholders. Structural positions are refused rather than rewritten: model names, tool names, ids, media references, JSON object keys, numeric values, and already-issued placeholders. A replacement in such a position fails the call with `redaction_immutable` instead of forwarding an unreviewed value.

Restoration is a single pass over the placeholders issued in the call, applied to response text, citations, and tool arguments before the release gate and client encoding. In JSON, only placeholders inside string literals are restored, and the restored value is escaped for that context. Streaming restoration holds a partial placeholder until the next fragment. Restoration never runs twice. The redaction index stored with the call records the label, value identity, position, and secret flag for each hit.

## Evidence and audit

Every agent instance has one HMAC chain. The event hash covers a canonical JSON encoding of the event, including the task, turn, instance, payload and previous hash, under a key derived from the instance key with the label `SafeAgent/ledger-chain/key/v1`. Sequence numbers start at one and are contiguous per instance; verification recomputes every hash and checks every `prev_hash`.

Candidate lookup uses an inverted index of item fingerprints. Every fingerprint is a keyed HMAC over normalized canonical content, scoped to the instance key, so the index cannot be reversed and cannot match across projects or keys. The online assignment row records the score, candidates, reasons, rule version and resolution time; it is evidence about the decision, not a second source of ownership.

Every append also writes a range checkpoint. Its Merkle root covers the event hashes of that append, its signature covers the checkpoint including its creation time and uses the checkpoint key derived with `SafeAgent/checkpoint/key/v1`, and its previous hash links to the previous checkpoint signature or, for the first checkpoint, to the first event hash of the range. Verifying an instance checks the chain and every contiguous range; the ranges must cover every event exactly once.

`export-bundle` produces a JSON package for one task containing every instance chain, the task authority chain, decrypted content reference bodies, lineage edges, per-instance reducer state, the reduced authority state, every instance and task range checkpoint, the active policy version and document, and a manifest signed with `SafeAgent/manifest/key/v1`; the manifest signature covers its generation time and verifier label. Findings are not included; gate checks travel inside the events.

`verify-task` reads the database and verifies every instance chain, every task authority chain and stored checkpoint for one task, one project, or a limited batch. `verify-bundle` verifies every bundled chain and range checkpoint, the content object hashes, the manifest, and every reducer state re-derived from its chain, in order: manifest version and signature, chains and checkpoint ranges, task and instance identities, derived state hashes, referenced content and object hashes, and finally the manifest hash. The package imports only the ledger and state packages, so verification needs no database.

```sh
build/bin/safeagent -config config.toml verify-task -project prj_1 -json
build/bin/safeagent -config config.toml export-bundle -project prj_1 -task tsk_1 -output evidence.json
build/bin/safeagent -config config.toml verify-bundle -file evidence.json
```

Retention bounds the audit horizon. Pruning removes whole tasks older than `projects.retention_days`, including their turns, instances, events, content references and checkpoints, so a bundle is the only copy that survives the retention window.

The scheme is symmetric. There is no public-key signature and no key rotation: rotating the instance key invalidates every chain, checkpoint, and bundle. Losing the key makes existing data unverifiable and encrypted content undecryptable.

## Known limits

- Coverage is placement-dependent. Content that never passes the gateway has no record.
- Lineage resolution is evidence-based. A client that sends no history, no provider link and no native hint becomes an independent task; ambiguity is visible as `lineage.unresolved`, not guessed. The online decision is recorded with its rule version and is not automatically re-resolved later; a later call that links to the task, or an administrator correction, changes what the console shows.
- A correction is a display overlay. It is not a signed fact, so an evidence bundle still contains the original task and instance chains; a reviewer must read the annotations to see the corrected view.
- Detection is rule-based. It recognises known shapes, declared sinks, and exact data-flow matches; it does not model intent and does not prove the absence of an attack.
- The decision model is a veto on one tool call. It is fail-open on unavailability, and its threshold and confidence gate are heuristics.
- Audit integrity is symmetric and per-instance. There is no third-party witness, no key rotation, and no public verifiability without sharing the instance key.
- Invariant findings are written during append. They inform audit and the console but cannot retroactively block a call that already ran.
- The approval replay invariant is defensive: the validated append path rejects a second consumption before the invariant can fire.

## Related

- [agent guide](README.md)
- [architecture](architecture.md)
- [engineering](engineering.md)
- [finding reference](reference/findings.md)
- [console error reference](reference/errors.md)
