# Capability

A capability is one class of authority, not a tool name. The gateway derives the effects an instance may perform from its declared tools, checks the effects a concrete call needs, and mints a signed token for a sensitive invocation. The task authority chain stores both the declaration and the per-call proof. This page describes the token, the constraints, attenuation, consumption and the failure modes. Approvals are described in [security](security.md); the authority chain is in [architecture](architecture.md).

## Effects

| Capability          | Meaning                         |
| ------------------- | ------------------------------- |
| `file_read`         | read a file or directory        |
| `file_write`        | create, modify or delete a file |
| `shell_exec`        | run a command or script         |
| `network`           | reach a network endpoint        |
| `external_send`     | send data outside the boundary  |
| `credential_access` | read or use a credential        |
| `payment`           | initiate a financial action     |

A tool maps to the effects its name and description imply, and the action gate maps a concrete call to the effect of its sink and target. The set is deliberately conservative. A tool whose declaration reveals no effect needs no grant; this covers deferred-tool search, task-list management, MCP helpers and a subagent's completion tool. A tool whose arguments later target a file or URL is still checked at call time and by policy.

At instance start the recorder writes a `capability.granted` declaration for each derived effect on the task authority chain. A delegation narrows those effects to the intersection with the parent's held set, so a child cannot acquire an effect the parent never had. A root instance may add an effect when the client declares a new tool mid-task; a delegated instance may add one only when its parent already holds it.

## Signed token

`ledger.CapabilityToken` is the durable proof for one invocation.

| Field | Meaning |
| --- | --- |
| `id`, `project_id`, `task_id`, `agent_instance_id` | the token and the one subject it belongs to |
| `capability` | the effect it authorizes |
| `constraints` | tools, sinks, labels, maximum uses and call budget |
| `intent_hash` | the concrete invocation it is bound to |
| `parent_token`, `approval_id` | the authority it narrows and the approval that supported it |
| `issued_at`, `expires_at` | its validity window |
| `key_id`, `signature` | the Ed25519 identity that issued it |

`capability.NewIssuer(keys).Issue` fills the id and a 24-hour default expiry when absent, requires the project, task, instance and capability, rejects an expiry that is not after issuance, and signs the canonical token payload with the `SafeAgent/capability` domain. The signature is base64url Ed25519 over the domain-prefixed payload.

`capability.Verify(token, public)` checks that signature with the public key. `capability.Authorize(token, request, now)` checks the subject, the capability name, expiry, every constraint, and for a sensitive capability requires a non-empty intent hash that matches the request. A verifier with only the public key can therefore check a token after the signing host is gone; online and offline verifiers call `authority.VerifyTokens` over a task chain before reducing it.

## Where tokens live

| Place | What it stores |
| --- | --- |
| `task_events` | the `capability.granted` payload carries the token or a declaration grant, and `capability.consumed` names the token, action, tool, sink and use count |
| `capability_grants` | the projected grant row with its constraints, encoded token, intent hash, approval id, parent token, key id and validity window |
| `task_authority_states.state` | the reduced token map, each with its token and recorded uses, plus the capability list |
| evidence bundle `task_authority` | the same reduced authority state for offline verification |
| `tool.call.authorized` | the effect name and approval id, not the token itself |

A declaration grant carries an effect id and no token; it states what an instance may perform. A per-call grant carries the signed token and is the only kind the reducer treats as a spendable authority.

## Constraints and attenuation

A constraint is an allowlist and a budget.

- `tools` limits the tool names the token may be spent on.
- `sinks` limits the sink classes it may reach.
- `labels` limits the label classes it may carry.
- `max_uses` limits how many spends the authority chain may record.
- `call_budget` is a second spend bound. The reducer enforces the tighter positive value of `max_uses` and `call_budget`; zero means unlimited.

An empty list means unconstrained, and a non-empty list on the parent is an allowlist for the child. `capability.Attenuate(parent, child)` requires the same capability, project and task, intersects each list, and rejects rather than clamps any widening: a child that names a tool, sink or label outside the parent, omits a list the parent constrains, asks for more uses or a larger budget than the parent, or asks for a later or absent expiry is refused. The child names the parent token, which is what the reducer follows when it validates the chain of authority.

## Issuance and consumption

The online path issues a token after the deterministic action gate, the invariant check, policy and the decision model have all allowed a side-effecting tool call. Only a call with a side effect gets a token; a read cannot be widened into a write later, so signing one would add an artifact nobody reads.

The issued token names the project, task and instance, one capability, the invocation hash as its intent hash, the approval that authorized it, a 15-minute lifetime, and constraints of the concrete tool name, the concrete sink and `max_uses=1`. The recorder appends `capability.granted` with `source=action_authorized`, `capability.consumed` and `tool.call.authorized` in one batch, so a token can never be spent without the authorization it paid for. If the batch cannot be appended, the call fails with `audit_unavailable` and the action is not released.

`capability.consumed` names the token, instance, capability, action, tool, sink and intent hash. The authority reducer looks the token up and calls `capability.Authorize` with the recorded tool, sink and use count, so a spend after expiry, a spend on another tool or sink, a sensitive spend without its intent, and a spend beyond the tighter of `max_uses` and `call_budget` are all rejected during replay. A token that names an approval also requires that approval to be granted in the reduced authority state.

A token that cannot be issued because the process has no signer fails the tool call with `capability_unavailable`. A token that cannot be appended fails the call with `audit_unavailable`; the action is not released.

## Failure modes

| Error | Cause |
| --- | --- |
| `ErrExpired` | the token's expiry is not after the request time |
| `ErrForeign` | the token names another capability, project, task or instance |
| `ErrBadTarget` | a constrained tool, sink or label does not match |
| `ErrExhausted` | the requested use count has reached `max_uses` |
| `ErrBadIntent` | a sensitive token is spent without its intent, or a present intent differs from the token's |
| `ErrUnknown` | the signature does not verify or no public key is usable |
| `ErrEscalation` | a child widens its parent or a token names another subject |
| `ErrUnapproved` | a token that names an approval is spent while that approval is not granted |

The authority reducer is keyless: it validates the subject, expiry, constraints, intent, use bound and backing approval, and `authority.VerifyTokens` adds the Ed25519 check for every verifier that holds the public key. Both `verify-task` and `verify-bundle` run that pass before reducing the task chain, so a token whose signature does not cover its constraints fails verification.

## Code entry points

| Concern | Entry point |
| --- | --- |
| token type and constraints | [internal/ledger/payload.go](../../internal/ledger/payload.go) |
| issue, verify, authorize, attenuate | [internal/capability/capability.go](../../internal/capability/capability.go) |
| online issuance and sink mapping | [internal/pipeline/policy.go](../../internal/pipeline/policy.go) |
| grant and consumption events | [internal/pipeline/recorder.go](../../internal/pipeline/recorder.go) |
| authority reduction and token checks | [internal/authority/authority.go](../../internal/authority/authority.go) |
| authority append and validation | [internal/storage/repository/task_authority.go](../../internal/storage/repository/task_authority.go) |
| declaration attenuation | [internal/authority/authority.go](../../internal/authority/authority.go) and `Recorder.attenuatedCapabilities` |
| signing identity | [internal/platform/signing](../../internal/platform/signing) |

## Related

- [agent guide](README.md)
- [architecture](architecture.md)
- [security](security.md)
- [ifc](ifc.md)
- [evidence](evidence.md)
