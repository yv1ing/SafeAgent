# Evidence

Keyless event hashes link each ledger chain. An Ed25519 checkpoint signs the Merkle root of each appended range. An evidence bundle includes the chains, checkpoints and content needed to verify the signed records offline.

## Event hashes

An event hash is keyless SHA-256. The material is a canonical JSON encoding of the event envelope, prefixed with the domain `SafeAgent/event` and a NUL separator. It covers the event id, task, turn, instance, project, sequence, kind, boundary, actor, principal, call and action anchors, the occurrence time in microseconds, inputs, outputs, checks, capture, payload and previous hash. The material also carries the algorithm and the event schema version, currently `2026.12`.

`ledger.Seal` canonicalizes the payload (sorting object keys, normalizing numbers, rejecting trailing data) and computes the hash. `ledger.VerifyChain` recomputes every hash from the event bytes, checks that `prev_hash` equals the previous event hash, checks that sequence numbers start at one and are contiguous, and rejects an event whose stored schema version is not the one this build understands. It needs no key, so any reader of an exported bundle can run it.

A keyless hash proves that two readers see the same event bytes. It deliberately does not prove who wrote them; the checkpoint signature over a range of hashes supplies that claim.

## Checkpoints

Every append writes one checkpoint over the contiguous range it wrote. A checkpoint carries the project, scope, task, instance, from and to sequence, event count, head hash, Merkle root, Merkle algorithm, previous checkpoint hash, key id, signature algorithm, signature, a final flag and the creation time. The scope is `instance` for an agent instance chain and `task` for the task authority chain.

The Merkle root folds the range. A leaf hashes the domain `SafeAgent/checkpoint`, the literal `/leaf`, the sequence number and the event hash; an inner node hashes the same domain, `/node` and the two child hashes. Binding the sequence number into the leaf means a range whose events were renumbered produces a different root even when the hashes themselves are unchanged. An empty range hashes sequence zero with an empty hash.

The signature is Ed25519 over the checkpoint payload with the `SafeAgent/checkpoint` domain. The payload covers every field, including the creation time in microseconds, and the verifier refuses a checkpoint that names another signature or Merkle algorithm. `prev_checkpoint_hash` names the previous checkpoint signature, so deleting or reordering checkpoints breaks the chain without an external witness. The final flag marks the last checkpoint of a closed chain; a verifier treats a final checkpoint that does not reach the chain head as a truncated tail, rejects a final checkpoint that is followed by another range, and requires the last checkpoint of every chain of an ended task, including the task authority chain, to be final and at its head. A task that has not ended is reported as `in_progress`.

## Bundle

`export-bundle` requires an output path (`-output`), reads one repeatable-read, read-only snapshot and builds a bundle with version `6`. It contains:

- the task and project ids and every agent instance id;
- every event of every instance chain;
- the task authority chain;
- decrypted content references with their labels and bodies;
- lineage edges;
- the per-instance reducer state;
- the reduced authority state, including signed capability tokens and their spend counts;
- every instance and task range checkpoint;
- the active policy version, hash and document;
- a manifest.

The manifest carries the bundle version, the bundle hash, the verifier name `safeagent/evidence`, the key id, the signature algorithm `Ed25519`, the public key, the generation time, and the signature. The bundle hash is SHA-256 over the marshalled bundle sections. The manifest signature covers the version, bundle hash, verifier, key id, algorithm and generation time under the `SafeAgent/manifest` domain, so a reader may re-indent the JSON file without breaking verification.

A bundle carries its own public key. `verify-bundle -public-key signing.pub` pins a key obtained out of band; without a pin, a valid report proves internal consistency but not which process produced the bundle.

## Verification order

`evidence.Verify` stops at the first failure and reports its code. The order is:

1. manifest version, verifier name and algorithm;
2. manifest signature;
3. presence of events;
4. bundle structure and bundle hash;
5. task and project identity of every event;
6. the bundled events grouped by instance, each chain through `VerifyChain`;
7. every instance checkpoint range, and confirmation that no task checkpoints exist without task authority events;
8. the task authority chain and its checkpoint ranges, when the bundle carries authority events or state;
9. the Ed25519 signature of every capability token in the task authority chain;
10. the re-derived authority state;
11. for an ended task, the final checkpoint of every chain at its head;
12. every re-derived instance state, one per instance chain;
13. the referenced content and object hashes.

Each instance chain is verified on its own sequence, so a bundle may carry several instances. The authority chain is verified separately with the same sequence and hash rules.

A state check re-runs the reducer over the bundled chain and compares the resulting state hash with the bundled state. The authority check does the same for the task authority chain. The content check requires a reference for every content id an event names, requires bytes unless the reference is opaque, and recomputes the object hash. A bundle that contains an instance chain but no state for it is refused; only a bundle with no instance events may omit the section.

`verify-task` applies the same chain, checkpoint and final-checkpoint checks against the database for one task, one project, or a limited batch, including a recomputation of every event hash, so a payload edited directly in the database is detected. It does not rebuild the derived rows; `RebuildTask` does that separately.

## Failure codes

| Code | Meaning |
| --- | --- |
| `manifest_version` | the bundle version is not `6` |
| `manifest_verifier` | the manifest names another verifier |
| `manifest_algorithm` | the signature algorithm is not Ed25519 |
| `manifest_signature` | the manifest signature does not verify |
| `events_missing` | the bundle has no instance events |
| `bundle_structure` | a bundle section cannot be marshalled |
| `manifest_hash` | the bundle hash differs from the manifest |
| `task_mismatch` | an event names another task or project, or a checkpoint scope and the chains differ in number |
| `chain:<instance>:sequence_gap`, `chain:<instance>:previous_hash_mismatch`, `chain:<instance>:invalid_payload`, `chain:<instance>:unknown_schema`, `chain:<instance>:hash_mismatch` | one instance chain fails its sequence, previous hash, payload, schema version or recomputed hash check |
| `instance_checkpoints_missing`, `task_checkpoints_missing` | a scope has no checkpoint |
| `task_checkpoints_unexpected` | the bundle carries task checkpoints without task authority events |
| `checkpoint_scope` | a checkpoint names the wrong scope |
| `checkpoint_project:<key>` | a checkpoint names a project that differs from its chain |
| `checkpoint_task:<key>` | a checkpoint names a task that differs from its chain |
| `instance_scope_missing`, `task_scope_missing` | a checkpoint has no instance or task key |
| `instance_mismatch`, `task_mismatch` | the checkpoint scopes and the chains differ in number |
| `checkpoint_missing:<key>` | a chain has no checkpoint |
| `checkpoint_range:<key>` | ranges have a gap, overlap or out-of-bounds edge |
| `checkpoint_count:<key>` | the recorded count differs from the range length |
| `merkle_root:<key>` | the folded root differs |
| `checkpoint_head:<key>` | the recorded head hash is not the range end |
| `checkpoint_chain:<key>` | the previous-checkpoint link is broken |
| `checkpoint_signature:<key>` | the Ed25519 signature does not verify |
| `checkpoint_algorithm:<key>` | the checkpoint names an unknown signature or Merkle algorithm |
| `checkpoint_key:<key>` | one chain uses more than one key id |
| `checkpoint_final_early:<key>` | a final checkpoint is followed by another range |
| `checkpoint_not_final:<key>`, `task_checkpoint_not_final` | an ended task lacks a final checkpoint at a chain head |
| `capability_signature` | a capability token in the task authority chain fails its Ed25519 check |
| `authority_events_missing`, `authority_state_missing` | the task authority section is incomplete |
| `task_authority_mismatch` | a task authority event names another task or project |
| `task_chain:<error>` | the task authority chain fails the same sequence or hash checks |
| `authority_reduce`, `authority_state_mismatch` | the authority state cannot be re-derived or differs |
| `state_missing:<id>`, `state_reduce:<id>`, `state_mismatch:<id>` | an instance state is missing, cannot be re-derived or differs |
| `content_missing:<id>`, `content_bytes_missing:<id>` | a referenced content object is absent |
| `content_hash:<id>` | the content bytes do not match the recorded object hash |

## Keys and domains

One Ed25519 identity signs every attestation the process makes. Each signed purpose has its own domain prefix, so a signature made for one purpose cannot be replayed as another:

- `SafeAgent/checkpoint` for checkpoint payloads and Merkle leaves and nodes;
- `SafeAgent/manifest` for evidence manifests;
- `SafeAgent/capability` for capability tokens.

The event hash is not a signature and uses no key; it prefixes its material with the `SafeAgent/event` domain.

`signing.Load` reads a PEM PKCS#8 private key and its public key, refuses a private file that is group or world readable, and refuses a public key that does not match the private key. The key is loaded at startup and is never derived from the encryption key.

## Failure modes and limits

- A task bundle covers one task. The signed lineage event records a predecessor task and call when available. A tool proposal can cite an earlier task's result by identifiers. These references attest to the recorded comparison. To check the source independently, verify the source bundle with a trusted key and compare task, action, event and content IDs. A missing source or a partial value index limits the claim. Neither a matching value nor a verified reply establishes an external side effect.

- A bundle with an unknown version, verifier or algorithm is refused rather than partially interpreted.
- A chain with a missing event, a changed payload, a reordered event or a changed sequence fails the hash or sequence check. A truncated tail is caught when the last checkpoint is marked final and stops short of the chain head; a chain whose last checkpoint is not final is verified against the events it carries.
- A checkpoint deletion or reordering fails the previous-checkpoint link. Rewriting a checkpoint requires the private key.
- A state or authority mismatch means the bundled state was edited or the chain was replayed with a different reducer. Verification refuses the bundle.
- An opaque content reference is accepted without bytes; a non-opaque reference without bytes fails.
- The scheme has no third-party witness and no key rotation. Rotating the signing key makes a new identity; it does not re-sign old ranges. Losing the private key does not make an existing bundle unreadable, because the bundle carries the public key, but it prevents new attestations under the old identity.
- An open task can only be reported `in_progress`; without a final checkpoint, dropping the tail of an open chain and its checkpoints cannot be detected locally. An ended task is protected because the final checkpoint pins the head both chains reached.
- Findings are not bundled. The checks that produced a decision travel inside the events, and the bundle carries the policy document that was active.

## Code entry points

| Concern | Entry point |
| --- | --- |
| keyless event hash and chain check | [internal/ledger/codec.go](../../internal/ledger/codec.go) |
| event envelope and schema | [internal/ledger/types.go](../../internal/ledger/types.go) |
| checkpoint, Merkle root, manifest, bundle | [internal/evidence/evidence.go](../../internal/evidence/evidence.go) |
| verification order and failure codes | [internal/evidence/verify.go](../../internal/evidence/verify.go) |
| Ed25519 identity and domains | [internal/platform/signing](../../internal/platform/signing) |
| checkpoint persistence | [internal/storage/repository/checkpoint.go](../../internal/storage/repository/checkpoint.go) |
| bundle assembly | `Store.EvidenceBundle` in [internal/storage/repository/query.go](../../internal/storage/repository/query.go) |
| CLI commands | [cmd/safeagent/main.go](../../cmd/safeagent/main.go) |

## Related

- [agent guide](README.md)
- [architecture](architecture.md)
- [security](security.md)
- [ifc](ifc.md)
- [capability](capability.md)
