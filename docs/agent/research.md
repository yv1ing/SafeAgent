# Research

For each work, this reference states the problem, mechanism, reported evidence, limits, and relation to the implementation.

The sources were checked on 23 December 2026. A paper's reported result is attributed to the paper. SafeAgent behavior is defined by the code and by the architecture, security, IFC, capability, and evidence pages. ContextSpy is included because its lineage specification informed the resolver, but it is an open-source technical specification with no peer-reviewed paper behind it.

Citations point to the primary paper page or the official standard. A peer-reviewed venue is named only when confirmed; preprints and specifications are labeled as such. When adding an entry, state the problem, idea, solution, evidence and limits, and the relation to the implementation, then add it to the citation index. A code change that alters a described behavior must update the corresponding entry in the same change.

## Research problem

Tool-using agents make model output consequential. A model reads instructions and data in the same token stream, calls tools with external effects, and carries state through conversation history, memory, compaction, delegated agents, and the environment. Protocol boundaries such as MCP and agent-to-agent interfaces widen the same channel. Four problems recur across the literature.

- **Instruction and data are not separated.** Text returned by a web page, file, email, or tool can steer the next action. Prompt-level defenses change probabilities; they do not establish which content may influence control flow.
- **Failure accumulates across state transfers.** A long task can fail when context is compacted, memory is consolidated, a workspace is rolled back, or a subagent returns. The final transcript may look plausible while the constraint that mattered was lost earlier.
- **Authority composes across agents and steps.** A call can be individually permitted and still exceed what the user asked for when combined with earlier reads, writes, delegations, or retries. Static roles and per-request checks do not say which principal delegated which effect.
- **Records are not automatically evidence.** Request logs show what was sent and received. They rarely bind content origin, approval scope, execution attempts, delegation membership, and a tamper-evident ordering into a form that an independent verifier can check.

The literature answers these problems from three directions: enforcement inside the agent or harness, runtime mediation at a tool or network boundary, and post-hoc provenance or audit. SafeAgent is a gateway, so its design is closest to the second and third directions; it borrows analysis ideas from the first without claiming control of the agent loop.

## Runtime enforcement and access control

### AgentGuard

**Problem.** Tool calls carry identity, arguments, and targets that ordinary request-level policy cannot evaluate. A framework that wants to decide before execution needs a mediation point between the agent and its tools.

**Idea.** Treat tool use as attribute-based access control. The decision should consider who is acting, which tool is called, with what arguments and target, and in which session, beyond a role or prompt alone.

**Solution.** AgentGuard places a small client SDK between the agent framework and its tools and a control service on the server. Before a call, the client sends the session, agent identity, role, tool attributes, arguments, and target. The server evaluates declarative policy and combines rule-based checks, LLM-assisted checks, and manual review to allow, deny, or refer a call. The client enforces the returned decision; the server keeps session state and an audit view.

**Evidence and limits.** The paper describes adapters for several agent frameworks and a visual policy console, but reports no quantitative benchmark or deployment study. The design assumes the framework routes tool calls through the SDK, and its stated future work includes broader framework support, multi-agent coverage, and monitoring of model input and output.

**In SafeAgent.** Policy receives similar attributes at the action gate: caller identity, tool name and schema, shown arguments, target, findings, and task trace. SafeAgent does not use an SDK. It observes a network request and holds a complete tool call before releasing it, so it works with any client that sends the call through the gateway. The trade-off is coverage: tool execution inside the host or outside the gateway is not intercepted. The action gate and the report of unobserved calls are the implementation boundary.

### AgentSpec

**Problem.** Safety requirements for agents are domain-specific, while model behavior is open-ended. Operators need a way to express a constraint and have it checked at runtime without retraining the model.

**Idea.** Express runtime rules in a small language built from a trigger, a predicate, and an enforcement mechanism. The trigger selects an agent event, the predicate decides whether the event is acceptable, and enforcement chooses what to do when it is not.

**Solution.** AgentSpec introduces a domain-specific language and intercepts agent checkpoints such as an action proposal, an observation, or a finish step. Predicates can be deterministic or model-assisted. Enforcement can halt, invoke an action, or ask the model to self-examine. Rules can be written by hand or generated by a model for review. The paper evaluates code-execution, embodied-agent, and autonomous-driving scenarios; rules prevented more than 90% of unsafe code executions, removed hazardous embodied actions in the tested cases, and ran with millisecond overhead.

**Evidence and limits.** The evaluation is domain-specific, and model-generated rules reached 70.96% recall in the embodied case and covered 5 of 8 driving scenarios. The work is checkpoint-based and does not predict future trajectories. Model self-examination is part of the enforcement surface and is therefore only as reliable as the model.

**In SafeAgent.** Project policy is an ordered CEL document evaluated at request, tool-call, tool-result, and response phases. Deterministic detectors and invariants run before optional model judgment. SafeAgent does not generate rules automatically, does not ask the model to repair its own action, and does not treat a predicate as an effect grant. Policy evaluation is bounded and recorded; a detector or policy failure follows the documented fail-closed or fail-open rule of the phase.

### GuardAgent

**Problem.** A generic classifier does not know an application's safety rules, and rule-by-rule code generation is costly. A separate guard could interpret a safety request and enforce it on a target agent.

**Idea.** Use a guard agent that turns a natural-language safety request into an explicit plan and then into executable guardrail code. Reasoning is done by a model, while enforcement is done by code.

**Solution.** GuardAgent analyzes the safety request, plans how to check the target agent's action, retrieves related demonstrations from a memory module, and generates guardrail code that judges the action deterministically. The paper reports guardrail accuracy above 98% on EICU-AC for healthcare access control and above 83% on Mind2Web-SC for web-agent safety, and was accepted at ICML 2025.

**Evidence and limits.** The benchmarks are application-specific, and the reported metric is guardrail accuracy; whole-task security is not measured. A generated checker can be wrong or incomplete, and the memory of prior tasks adds both adaptation and state that must be trusted.

**In SafeAgent.** The optional decision model is a narrower version of the same idea. It answers one authorization question about a pending side-effecting call after deterministic gates allow it. It cannot release a blocked call, does not generate code, and does not retain task memory across runs. The gateway records the veto, confidence, and fixed rule id, but not the model prompt or answer. This limits both the model's reach and the evidence available to explain a veto.

### Progent

**Problem.** Least privilege is easy to state and hard to maintain for an agent. The permitted calls depend on the user's task, and a policy that is too broad leaves the agent exposed while one that is too narrow blocks useful work.

**Idea.** Represent privileges as symbolic rules over tool names and typed arguments. Let a model draft and update the policy from the task, but make every update pass through a deterministic check that decides whether it narrows or expands the permitted action set.

**Solution.** Progent checks each tool call against a JSON-Schema-like policy evaluated deterministically, with forbid rules taking precedence and unmatched calls denied by default. An LLM generates the initial policy and proposes updates as context changes. A Z3 solver compares the old and new policies: if the new policy allows only calls the old one allowed, it applies automatically; otherwise it is an expansion and needs approval. This is the paper's monotonic confinement property. On AgentDojo, attack success fell from 39.9% to 1.0% with utility maintained; on ASB it fell from 70.3% to 3.9%. Only 6% of updates on AgentDojo needed approval. The system can run as a library, an SDK wrapper, or a proxy, including an MCP incarnation.

**Evidence and limits.** The security argument depends on the correctness of the policy and the comparison; a human can still approve a bad expansion. The paper notes that proxy mode cannot protect built-in tools that bypass the proxy, that preference manipulation within allowed actions is out of scope, and that the evaluation is text-only.

**In SafeAgent.** SafeAgent borrows approval binding, capabilities with explicit constraints, attenuation, and execution at the action boundary. It does not generate policy with a model or prove narrowing with an SMT solver. Policy is written by operators; approvals and capability tokens are validated as event sequences against a concrete invocation hash. This keeps policy origin and replay behavior inspectable, at the cost of expert maintenance and the absence of a formal shrinking guarantee. The signed capability token carries tool, sink, label, use, budget, expiry, and intent constraints; `capability.Attenuate` refuses any widening and does not clamp values back into range. Online issuance currently mints a one-use token for a concrete call; task-derived policy generation and update proofs remain future work.

## Information-flow control and capability confinement

### CaMeL

**Problem.** Prompt injection cannot be ruled out at the model layer. If untrusted data can reach the component that chooses the next tool call, a sufficiently persuasive string can redirect execution.

**Idea.** Separate planning from data processing. A privileged model sees only the trusted user request and tool documentation and produces an explicit program. A quarantined model processes untrusted content without tool access. An interpreter tracks capabilities on values and blocks tool calls whose data flow violates policy.

**Solution.** CaMeL's privileged planner emits a restricted Python program containing explicit control and data flow. A quarantined model reads untrusted data and returns values without calling tools. The interpreter attaches capability metadata to values, records dependencies, and evaluates policies at tool-call boundaries. On AgentDojo, CaMeL completed 77% of tasks with its security guarantee against 84% undefended. The paper reports attack success reduced to zero in several model and policy configurations and a cost of roughly 2.8 times input tokens and 2.7 times output tokens.

**Evidence and limits.** The guarantee assumes a trusted user request, a correct policy, uncompromised memory, and the restricted planner; it is not a proof that all injection disappears. Text-only manipulation such as a misleading summary is outside the data-flow property. Policy authoring, confirmation fatigue, side channels, the restricted execution model, and the absence of rollback for partially executed side effects are acknowledged limits. The paper also warns that permitted small actions can be composed into a harmful flow.

**In SafeAgent.** SafeAgent does not split the model or rewrite the agent's control flow. It observes messages at the boundary, labels each content reference with integrity, confidentiality, and taint, and requires approval or blocks when a labeled value reaches an effectful or public sink. The label join is monotone, joins keep all source references, and a finding points to the content that entered the action. The difference is epistemic: the gateway cannot see how the model derived an argument, so it privileges boundary provenance over an internal program proof. A paraphrase that changes the value beyond the flow detector's shared span can lose the textual link, although the stored label and approval gate still apply to the observed content.

### FIDES

**Problem.** A planner that sees untrusted tool output can have its context tainted, yet hiding every tool result makes many tasks impossible. The policy needs a finer decision than "never let untrusted text reach the model".

**Idea.** Track dynamic information-flow labels over values and the planner context, then allow a value to be stored in a labeled variable outside the context until a tool call needs it. Add constrained model queries whose output labels reflect what they can reveal.

**Solution.** FIDES uses a lattice of integrity and confidentiality labels and two primitives: selective hiding, which keeps a disallowed result in a fresh variable with its label, and constrained inspection, which sends content to an isolated model with a restricted output type. Policies are predicates over labels. The paper defines two families, trusted action (P-T) and permitted flow (P-F), and proves integrity non-interference and explicit secrecy under their assumptions. On AgentDojo with gpt-4o, successful tool-knowledge injections fell from 163 without defense to 1 with Fides and policies.

**Evidence and limits.** The confidentiality property covers explicit flows only; implicit leakage through whether or how a tool is called falls outside it. Policies apply to tool calls, and final answers remain outside their scope, so text-only injection is still possible. The guarantee assumes a deterministic planner, trusted wrappers, and correct labels. Without policy checks, FIDES is still vulnerable, and policy checks lower utility; with policies the paper reports up to a 24.5% drop for Fides and larger drops for the basic planner in some settings.

**In SafeAgent.** The label lattice in [ifc](ifc.md) is directly in this family: integrity orders `trusted`, `unknown`, `untrusted`; confidentiality orders `public`, `private`, `user_identity`, `secret`; taint is sticky; provenance keeps source references. Every boundary use has its own label, so equal bytes seen at two boundaries do not share a label. The gateway applies the IFC logic at observation boundaries and does not run inside a planner. It does not maintain a variable store, a quarantined model, or a label for a value after an unseen transformation. The flow detector checks explicit textual reuse over observed content. It does not propagate taint through the model's semantics.

### Design patterns for prompt-injection resistance

**Problem.** Model-level advice and classifiers raise the cost of an attack without changing the fact that instructions and data arrive in one channel. Many applications can instead be structured so untrusted input cannot select or alter a consequential action.

**Idea.** Choose an architecture whose allowed behavior is small enough to reason about. The paper presents six patterns: action-selector, plan-then-execute, LLM map-reduce, dual LLM, code-then-execute, and context-minimization. Each constrains either who sees untrusted data, when the plan is fixed, or how results are aggregated.

**Solution.** Action-selector restricts the model to selecting from pre-approved actions. Plan-then-execute fixes the action sequence before untrusted data arrives. Map-reduce isolates each untrusted item and constrains the reduction. Dual LLM keeps a tool-using planner separate from a tool-free reader. Code-then-execute generalizes the fixed plan into a program. Context-minimization removes the user prompt or other content once it has served its purpose.

**Evidence and limits.** The patterns trade autonomy for security and assume the task can be constrained accordingly. Plan-then-execute still lets untrusted data choose parameters, map-reduce still lets an item affect its own result, and dual LLM depends on constrained or symbolic outputs. The paper recommends combining patterns and warns that no single pattern fits every threat model; it does not provide a quantitative benchmark.

**In SafeAgent.** The gateway cannot impose plan-then-execute or quarantine a model on an arbitrary client. It can enforce the parts that are observable at the boundary: redaction, content labels, approval for untrusted-to-effect flows, capability limits, and a policy over shown values. It therefore complements an agent that already uses one of these patterns, but does not create control-flow integrity by itself. A deployment that wants the stronger property has to constrain the agent or harness as well as route it through the gateway.

### CAPMAS

**Problem.** Passing a user's full identity or full permission set to every subagent exposes too much authority. Centralized authorization calls add latency and still leave the policy too coarse for a natural-language task.

**Idea.** Scope a query's privileges before execution, then delegate them as offline, tamper-evident capability tokens whose authority can only narrow along the chain.

**Solution.** CAPMAS maps a query to a bounded privilege set with a contrastive semantic-scoping model, then uses Macaroon-based capability tokens for delegation. Tokens can be verified offline and attenuated monotonically across agents. In the paper's evaluation, delegation was about 30 times faster than OAuth 2.0 Token Exchange with half the network calls, semantic scoping retrieved over 90% of the intended privilege bundle in 17 ms on a schema of more than 3,100 endpoints, and the approach reduced unnecessary privileges by 99.5% relative to propagating the user's full set.

**Evidence and limits.** The paper reports synthetic and benchmark-scale results but no explicit limitations section. Semantic scoping is learned, so its errors matter; the guarantee is bounded privileges relative to what the scoping step selected.

**In SafeAgent.** Capability tokens are Ed25519-signed typed payloads with subject, capability, constraints, intent hash, expiry, parent token, approval id, and key id. The authority reducer checks subject, expiry, constraints, intent, and use count; `authority.VerifyTokens` checks signatures before online or offline reduction. The schema and `Attenuate` support parent-token chains, but the online path currently issues a per-call token after deterministic gates and does not derive every token from a task-scoped parent. SafeAgent does not use learned privilege scoping. The trade-off is explicit, reviewable authority at the cost of more manual setup and weaker automatic narrowing.

## Observability, lineage and task boundaries

### State-transfer auditing

**Problem.** Long-horizon agents fail at boundaries between working context, session history, memory, the environment, and the inference server. Request traces and lifecycle spans record prompts and tool calls but omit source trust, compaction diffs, memory lineage, approval execution counts, and the binding between a snapshot and server cache state. Attribution then points at the wrong step or misses a replayed approval.

**Idea.** Place an audit point at every state transfer, emit a minimal hash-chained record with labels and authorization, and reuse the record for retrospective attribution and online controls.

**Solution.** The paper defines eight transfer types (observation, context assembly, compaction, memory write, consolidation, action, rollback, and delegation), three failure modes (unchecked admission, lossy rewriting, incomplete restoration), and a record carrying identity, authorization, inputs, outputs, checks and obligations, and binding fields. Records link content through a lineage graph. The controls built on them include least-privilege capabilities, replay-resistant approvals, information-flow labels, obligation monitoring, recovery snapshots, and failure attribution. In a fault-injection evaluation of 240 trajectories (120 benign and 120 injected across six families), the full schema reached 98.3% recall with 0% false positives, while deterministic checks alone reached 91.7%. Wrapper overhead was reported at tens of microseconds and about 524 bytes per record; model-based checks were excluded from that figure.

**Evidence and limits.** The evaluation uses author-constructed faults and does not measure production traffic. The authors acknowledge that write-time labelers are attackable, opaque commercial APIs hide cache state, unlogged side channels and skipped records remain open, model-based constraint retention has unmeasured production cost, and technical attribution is not legal accountability.

**In SafeAgent.** This is the closest structural source for the task model. SafeAgent uses a task as the analysis unit, events as boundary records, one hash-linked chain per agent instance and one authority chain per task, signed Merkle checkpoints, content references with labels, approvals and capability consumption, a reducer state, and an offline evidence bundle. The gateway is a standalone recorder and does not run as harness middleware. It can observe model calls, tool proposals and results, context assembly, delegation, and policy changes that cross the network. It cannot see local memory, workspace rollback, hidden harness state, KV cache, or a model's internal rewriting. Coverage and capture gaps make that limit visible; recorder identity attestation and a labeled lineage benchmark are not implemented.

### Observability for delegated execution

**Problem.** Standard traces record actor, action, resource, and parent span, but not which delegation an event belongs to. The paper proves that delegation membership is not identifiable from such observables: different delegation assignments can produce identical traces, especially when subagents run in parallel, retry, or interleave tool calls.

**Idea.** Separate the execution graph (causal flow) from the authority graph (delegation and its lineage), and bind each event to a delegation at execution time through a gateway and a common information model.

**Solution.** A gateway at the invocation boundary mints and propagates delegation identifiers, authenticates the binding, normalizes tool operations to coarse canonical verbs, and marks missing context as unbound; it does not guess. The data model keeps execution, delegation assignment, and authority lineage as distinct structures, with invariants for consistency, closure, and binding integrity. In synthetic workloads with 80–95% coverage, the model recovered delegation membership for covered events by construction and reduced forensic query construction from 6–14 operations to 1–3. The gateway's measured p50 latency was about 0.01 ms (p95 about 0.29 ms) in a small LangGraph micro-deployment.

**Evidence and limits.** Only actions crossing an instrumented boundary are attributable. Out-of-band execution is invisible, intent and injection diagnosis are out of scope, and binding assumes authenticated principals and stable propagation through child agents. The overhead measurements are from a micro-deployment.

**In SafeAgent.** The two authoritative chains separate execution observations from approvals, capability grants, and delegation authority. `lineage_edges` connects continuation, delegation, data use, result reporting, and authorization. SafeAgent does not mint a delegation identifier at the tool boundary; it infers delegation from a parent tool's prompt, native hints, definition changes, and content overlap, and keeps ambiguity as `lineage.unresolved`. The paper's result explains why this inference is structurally limited: traffic evidence can suggest a delegation but cannot prove membership when two assignments fit the same observations. Resolving the limitation requires recorder or gateway-minted delegation context bound at execution time.

### AgentSight

**Problem.** Application logs expose model intent while operating-system traces expose low-level actions, and the two views remain disconnected. Seeing a prompt and a syscall does not establish which model output caused the syscall.

**Idea.** Observe an agent from outside the application at stable system boundaries, then correlate semantic traffic with process activity.

**Solution.** AgentSight uses eBPF to capture decrypted TLS traffic to model backends and kernel events for process execution and file activity. It reconstructs streaming model responses, builds a process tree, and correlates the two streams using process lineage, temporal proximity, and argument matching. A secondary model analyzes the correlated trace. The paper reports less than 3% overhead and case studies involving prompt injection, reasoning loops, and multi-agent file contention.

**Evidence and limits.** The evaluation is case-study oriented, and a secondary model's interpretation inherits model error and prompt-injection risk from the trace it reads. Kernel tracing requires host privilege and observes the host; it does not see the application's policy semantics. The abstract reports no detection-rate benchmark or false-positive analysis.

**In SafeAgent.** SafeAgent does not run inside the host or use eBPF. It sees the model and tool traffic that reaches the gateway and records protocol-level and semantic events there. AgentSight is complementary: host-side observation could supply the tool execution and filesystem evidence that a network gateway cannot see, while SafeAgent supplies policy decisions, labels, and a verifiable boundary record. No integration exists today.

### ContextSpy

**Problem.** Agents often send a full or partial transcript without a provider predecessor identifier. Investigators still need to know which request followed which, and a naive rule based on timestamps or request order produces false links after retries, forks, and restarts.

**Idea.** Use exact provider links when present; otherwise infer a predecessor from retained context fingerprints, the most recent output, and candidate margins. When the evidence is ambiguous, report it and leave the parent unchosen.

**Solution.** ContextSpy's technical specification defines exact lineage from a provider-issued predecessor response and inferred lineage from block content, ordering, carried parent output, and tool identifiers. Its published thresholds require a score of at least 0.80 and a lead of at least 0.15 over the next candidate; candidates below the threshold remain unresolved, and timestamps or consecutive request numbers never create an edge. Scores serve as diagnostic evidence and are not calibrated probabilities.

**Evidence and limits.** This is an open-source tool specification with no peer review behind it. It describes one implementation and does not report a validated accuracy benchmark. Its own documentation acknowledges that inferred lineage can change as new evidence arrives.

**In SafeAgent.** The resolver follows the same broad design with a bounded candidate window, exact provider and history links, weighted content overlap, tool identifiers, a lead requirement, and an explicit `lineage.unresolved` result. `lineage.v3` adds a native-session continuation rule: a sole same-session candidate can be accepted at 0.55 when there is no new user message. That relaxation is project-specific and is not part of ContextSpy's documented 0.80 threshold; it improves continuation recall for clients that reuse a session identifier but can merge a low-overlap request into an earlier task. The recorded assignment and rule version make the decision visible, but the difference should be part of any lineage evaluation.

### Task segmentation

**Problem.** A long session can contain several goals, interrupted work, retries, and corrections. Treating every user message as a new task loses context; treating the whole session as one task lets unrelated goals share authority.

**Idea.** Separate goal boundaries from turn boundaries and allow a resumed goal to rejoin its earlier task when the interaction shows it is a continuation.

**Solution.** Dialogue-segmentation work such as S3-DST jointly segments open-domain conversations and tracks state with structured prompting. More recent agent work makes the segmentation task explicit. SkillTide partitions a session into tasks represented by an intent, a set of interaction indices that need not be contiguous, and a relation label such as supplement, refinement, retry, correction, or clarification; a resumed goal can therefore rejoin its earlier task. Task Model Induction separates latent tasks in computer-use traces and builds a goal hierarchy for each.

**Evidence and limits.** LLM segmentation can use semantic context that a gateway lacks, but it depends on summaries, model judgment, and an extra inference step. SkillTide reports no standalone segmentation-accuracy metric and relies on indirect ablation evidence. Its evaluation comes from a production deployment, with no controlled boundary benchmark. Because segmentation controls authority boundaries, an incorrect merge is more serious than a display-only misclassification.

**In SafeAgent.** SafeAgent separates a task (one user goal), a turn (one user input), and an agent instance (one execution). It does not ask a model to segment sessions. Boundaries come from provider links, verified history prefixes, tool-result matches, content overlap, and native hints, with a new user message opening a turn while a tool result or assistant continuation stays in the turn. A call that cannot be linked starts a new task. This avoids an LLM dependency in the ownership path and keeps decisions replayable, but it cannot recover a goal that has no observable continuation evidence. Unresolved state and administrator read-time annotations provide the correction path; annotations do not rewrite signed event ownership.

## Diagnosis, evidence and governance

### AgentDoG

**Problem.** Guardrails usually return a binary safe or unsafe label. That answer does not tell an operator where the risk came from, which failure mode occurred, or what harm was at stake, and it does not cover seemingly safe behavior that is still unreasonable.

**Idea.** Make diagnosis a first-class output. Classify risk along source, failure mode, and consequence, and train guard models to predict the dimensions as well as the verdict.

**Solution.** AgentDoG defines an 8-category risk-source axis, a 14-category failure-mode axis, and a 10-category real-world-harm axis. It releases ATBench, 500 trajectories split evenly between safe and unsafe with an average of 8.97 turns and 1,575 unique tools, and evaluates 4B, 7B, and 8B guard models on trajectory classification and fine-grained diagnosis across R-Judge, ASSE-Safety, and ATBench. The taxonomy also distinguishes behavior that is unsafe from behavior that appears safe but is unreasonable.

**Evidence and limits.** The models are text-trajectory monitors, not enforcement mechanisms, and multimodal GUI support is left for future work. ATBench labels unsafe behavior from observable evidence, and fine-grained diagnosis is evaluated only on unsafe cases. The taxonomy is a diagnostic language; it does not decide which action should be blocked.

**In SafeAgent.** Finding classification uses the same three axes and records the catalogue and taxonomy versions so labels are comparable only across matching versions. The gateway does not train a guard model. Deterministic invariants and detectors produce findings first, and an optional decision model can only add a veto. The taxonomy is therefore an explanation and review aid, not a classifier that grants or removes authority. The mapping is versioned in `internal/threat`; the `NOTICE` file records the taxonomy adaptation.

### Evidence model for agentic processes

**Problem.** Hashes, signatures, and anchors are often described as if they proved more than they do. A hash proves representation integrity, a signature proves who signed, and an anchor proves a commitment existed, but none of them alone proves that the recorded action was authorized, complete, or effective.

**Idea.** State the evidentiary claim explicitly, then name the mechanism, assumptions, limits, and threat for each claim. Treat an audit result as a claim supported by a chain of mechanisms; a log format by itself proves little.

**Solution.** The proposed evidence model distinguishes 14 claims: artifact integrity, temporal existence, provenance, approval evidence, declared ordering, capture, relevance, deliberation traceability, monitoring, anchoring authorization, policy assessment, risk treatment, mitigation implementation, and management response. It connects each claim to assumptions such as reliable key binding, controlled sequence generation, correct integration, independent capture, and policy currency. It also stresses that capture completeness is relative to an independently defined expected-event set, and that an audit agent's finding is itself a claim that needs a separate trust domain and review.

**Evidence and limits.** The model is conceptual and does not validate an implementation or prove legal compliance. Its main contribution is a discipline for stating limits. A content hash says little about semantic truth, an approval record does not by itself establish authorization, and a coverage metric cannot prove that no off-system event occurred.

**In SafeAgent.** The evidence bundle supports artifact integrity (content hashes), provenance (Ed25519 checkpoints and manifest), declared ordering (sequence and previous-checkpoint links), approval evidence (task authority events linked to invocation hashes), and policy assessment (the active policy version and document). It does not establish semantic truth, independent capture completeness, or legal responsibility. Coverage is computed from observed boundaries, expected boundaries, and gaps; it is a monitoring signal, not an external audit of all agent activity. The gateway signs and records in one process, so signer separation and independent assessment are weaker than the model recommends; the bundle's public key must be pinned out of band to prove who produced it.

### Tracekit

**Problem.** An agent that can edit its own logs cannot be trusted to leave a complete record of a harmful action. A log written beside the effect can be rewritten before anyone checks it.

**Idea.** Place a signer outside the agent's control on the tool-call path, decide policy before execution, and export a bundle whose integrity, ordering, and assurance can be verified independently.

**Solution.** Tracekit evaluates each tool call with an isolated signer, signs the call, decision, and result as Ed25519 records in a per-run hash chain inside an RFC 6962 Merkle tree, and lets independent witnesses cosign checkpoints. A run exports a `.tkb` bundle checked by Python and TypeScript verifiers with pinned keys. It also compares the user request, the model's pre-call statements, and the action, and supports replay-based causal attribution. In 21 experiments, the signed log alone caught 6 of 8 tamper classes, witnesses caught the other two, and all 33 forgeries were rejected; signer round-trip median was 0.45 ms.

**Evidence and limits.** The author describes policy as a tripwire. Protection depends on the signer and credentials the agent cannot reach. Rules blocked 570 of 570 harmful calls when written with knowledge of the corpus, but only 211 of 420 when written blind. The signer-isolation claim has a development-mode exception. The abstract reports results without full experimental conditions.

**In SafeAgent.** SafeAgent also writes authorization before releasing a side-effecting call: the capability grant, consumption, and tool authorization are appended in one batch, and an append failure refuses the call. Its signing key is held by the gateway process, not by a separate signer service, and it has no external witness or transparency log. The analogous guarantee is therefore "the gateway record cannot be silently altered after append without the gateway key", not "the gateway itself cannot be compromised". The evidence bundle's key pin and the ledger's append-only checks define the exact claim.

### Agent Flight Recorder

**Problem.** A long-running agent may perform thousands of actions. An incident needs an independently verifiable trail with inclusion proofs and a way to prove that a historical record existed before an investigation began.

**Idea.** Record a compact semantic event for every action, chain and batch the records, and anchor periodic roots outside the operator's database.

**Solution.** Agent Flight Recorder uses an eight-field canonical event covering intent, policy evaluation, approval, execution, effects, context, code, and delegation provenance. Hash chains and Merkle batches give integrity and inclusion proofs, and periodic on-chain epoch roots provide an anchor that does not require a pre-agreed trusted intermediary. On synthetic workloads it reports 100% detection of edit, delete, reorder, and fork tampering with zero false positives, about 48 microseconds and 512 bytes per event, and structured forensic queries with much higher precision than text search.

**Evidence and limits.** The evaluation uses synthetic workloads, and the page does not give a threats-to-validity section. Anchoring cost and chain choice are deployment decisions; the anchor proves existence of a commitment, not the truth of the content or that all events were captured.

**In SafeAgent.** The ledger uses keyless SHA-256 event hashes and carries a Merkle root in every signed range checkpoint, with a previous-checkpoint link. This gives inclusion and ordering inside the record and detects truncation of an ended task through the final checkpoint. It has no external anchor and no public transparency service, so an operator who retains the signing key could create a different history that is internally consistent. The offline bundle is the portable unit; a future anchoring or witness integration would extend the claim without changing the event format.

### Janus

**Problem.** A record that is written after an effect can be lost in a crash or edited between approval and execution. An auditor needs to know that the decision existed before the effect and that the still-available effect matches the approved one.

**Idea.** Place the signed, hash-chained log on the effect path. Compute gates only from the log so an auditor can recheck decisions offline.

**Solution.** Janus records proposals, verdicts, and validator or human responses before execution or release. In an MCP deployment, effects are held until verification; in an SDK deployment, a cooperating client executes after verification. The paper evaluates crash injection, offline verification of a 100-million-event log in 254.5 seconds, and a lending workflow. It reports a post-approval substitution flaw, a first fix, five bypass routes, and cases where an understated declared amount still led to payment.

**Evidence and limits.** SDK protection depends on a cooperating client, and the paper explicitly leaves some properties unguaranteed. The substitution case is a useful warning: binding an approval to a request is not enough if the effect path can replace the approved arguments or amount after approval.

**In SafeAgent.** The approval invocation hash covers the agent key, task, tool name, canonicalized arguments, and target, and a retry must present the same hash; the authority reducer rejects a changed hash, expiry, or use count. The capability token binds the concrete invocation through its intent hash, and the grant, consumption, and authorization share one append batch. This addresses the substitution class within the gateway's observed call. It does not prove that the client executed the same arguments on an unobserved host, and it still relies on a cooperating gateway path for HTTP effects; the trust boundary is the traffic that crosses the gateway.

### Surveys and governance frameworks

**Problem.** Research on prompts, tools, memory, observability, and audit is fragmented. Practitioners also need a vocabulary for risk management and compliance that does not confuse a log with a control.

**Idea.** Systematize the field around provenance, trust, and authorization, and map operational capabilities to governance functions while keeping the mapping honest about what a record proves.

**Solution.** *From Agent Traces to Trust* surveys evidence tracing and execution provenance across trace sources, units, relations, granularity, representations, and trust functions. It identifies three gaps: fine-grained provenance is rarely integrated with multiple trust functions, no surveyed benchmark evaluates a complete provenance chain, and tamper-evident or attested traces are rarely reported. *SoK: Trust-Authorization Mismatch in LLM Agent Interactions* reviews more than 200 papers with a Belief-Intention-Permission framework and argues that static permissions are structurally decoupled from an agent's changing runtime trustworthiness. *From Prompt Injections to Protocol Exploits* catalogs more than 30 attack techniques across input manipulation, model compromise, system and privacy attacks, and protocol vulnerabilities including MCP and agent-to-agent interfaces. The OWASP Top 10 for LLM Applications 2025 names prompt injection, sensitive information disclosure, and excessive agency among its ten risks; NIST AI RMF 1.0 organizes governance, mapping, measurement, and management of AI risk.

**Evidence and limits.** Surveys synthesize heterogeneous systems and can blur prototype results with production guarantees. OWASP and NIST are risk and governance frameworks and do not define a runtime architecture. A policy, finding, or evidence bundle can support a control or measurement, but having logs is not the same as satisfying a compliance requirement.

**In SafeAgent.** The survey gaps match the current design: provenance is split across content references, two chains, and reducer state; there is no public end-to-end provenance benchmark; and the record is tamper-evident only under the gateway's signing-key assumption. Protocol normalization expands the gateway's attack surface because tool schemas, tool results, and protocol features are untrusted input. SafeAgent does not yet map findings to OWASP entries or NIST functions, and it does not generate compliance reports. Those mappings belong in policy and reporting layers, not in the ledger's truth claims.

## Synthesis

The literature converges on a small set of separations: instructions from data, execution from authority, observation from proof, and a proposed action from the decision that releases it. SafeAgent implements those separations at the gateway, which determines both what it can control and what it can claim.

| Problem | Research direction | SafeAgent choice | Cost or gap |
| --- | --- | --- | --- |
| Unit of analysis | task-level state transfers | task, turn, agent instance, event chain, authority chain | only observable transfers; local harness state is missing |
| Control point | agent SDK, harness middleware, proxy, or gateway | network gateway with no client change | bypassed tool execution and host effects are invisible |
| Content security | IFC, taint, capability confinement, dual LLM | labels on content references, deterministic gates, approval for untrusted effect flows | labels stop at observed boundaries; no planner-level control flow proof |
| Authority | least privilege, approvals, attenuating tokens | signed per-call capability tokens and task-scoped approvals | no learned scoping or SMT narrowing proof; online tokens are not a full delegation tree |
| Lineage | exact and inferred links, explicit delegation binding | exact links, weighted overlap, native hints, unresolved state | delegation is inferred from traffic, not bound by an execution-time delegation id |
| Diagnosis | risk taxonomies and diagnostic guards | AgentDoG-style three-axis findings with versions | no trained diagnostic model; deterministic coverage is pattern-based |
| Evidence | hash chains, signed checkpoints, witnesses, anchors | two chains, signed range checkpoints, offline bundle | one signing identity, no witness or anchor, bundle key must be pinned |
| Evaluation | AgentDojo, ASB, ATBench, fault-injection suites | internal acceptance lab and unit tests | no public cross-system or long-horizon adversarial benchmark |

The combination makes the gateway boundary reviewable: content origin, authority, decisions, and gaps are recorded together and can be checked after the fact. That is useful where an organization cannot modify every agent, needs one policy point across protocols, or must explain why an action was allowed. It does not replace sandboxing, endpoint security, model safety work, or an agent architecture that keeps untrusted data away from consequential control flow.

## Current limits

- **Observational completeness.** The gateway record covers traffic that reaches it. It cannot observe host execution, workspace rollback, hidden memory, KV cache, or a tool that bypasses the network path. Coverage and capture gaps describe the visible denominator; they do not prove that nothing happened off-system. Recorder identity attestation and an independent expected-event inventory are still missing.
- **Complete mediation.** Provider-executed server tools have already run when the response reaches the gateway, so a decision can refuse the response but cannot undo the action. The effect classifier derives capabilities from tool names and descriptions, and an unrecognized target becomes `unknown`; known implementation edges such as server tools skipping some detectors and unknown sinks not satisfying `HasSideEffect` mean the action gate is not complete mediation for every traffic shape. Strengthening sink classification and server-tool handling is a prerequisite for a stronger claim.
- **Lineage uncertainty.** A client that sends no history, no provider link, and no native hint becomes a new task. The same-session 0.55 continuation rule can accept a candidate with no content overlap, while parallel subagents and retries can produce genuinely ambiguous parents. Without an execution-time delegation binding or a labeled lineage benchmark, the resolver can report evidence but cannot prove ownership. Administrator corrections change the read view, not the signed ownership.
- **Semantic limits.** Deterministic detectors recognize known patterns, schemas, declared sinks, and exact repeated spans. They do not infer intent or prove that an attack is absent. The optional decision model receives the task and declared tools, not untrusted tool output, and can only add a veto to an allowed side-effecting call; it fails open when unavailable. Response review uses a bounded inspection window; content beyond the window is not a semantic guarantee.
- **Policy and authority.** Policies are authored by operators and can be incomplete or wrong. There is no solver check that a policy update only narrows the allowed action set, no task-driven policy synthesis, and no formal guarantee that two operator rules compose without gaps. Approval binds one invocation, but an operator can still approve a bad action, and a policy or approval change does not repair an already issued capability.
- **Evidence trust.** One Ed25519 identity signs checkpoints, manifests, and capability tokens in the same process that records events. There is no key rotation, transparency log, third-party witness, or external anchor, and no separation between recorder and signer. Because a bundle carries its own public key, verification without an out-of-band pin establishes internal consistency only; provenance depends on the pin. Findings are derived projections and are not bundled as signed facts. Gate checks inside events carry the reason for a decision.
- **Evaluation.** The acceptance lab exercises protocols, real agent CLIs, browser flows, faults, and performance, but it is not a cross-system security benchmark. AgentDojo, ASB, and ATBench measure different units, threat models, and utility trade-offs, and none of them evaluates SafeAgent end to end. Results on the internal lab do not establish detection rates against adaptive attacks, long-horizon state loss, or delegation confusion.

## Research roadmap

The roadmap orders work by the claim each item would make possible. Every item needs an observable acceptance signal; adding a component alone is not enough.

| Direction | Research basis | Work | Acceptance signal |
| --- | --- | --- | --- |
| Complete mediation | state-transfer auditing; Progent proxy limits | classify every effectful sink, handle provider-side tools explicitly, and bring host-side execution into the record through a trusted adapter | an adversarial matrix shows every declared effect is blocked, approved, or reported as a named gap |
| Delegation and lineage | delegated-execution observability; ContextSpy; task segmentation | mint or accept a delegation context at execution time, preserve unresolved evidence, and build a labeled task-lineage corpus including resumed goals and parallel subagents | published labeling rules, agreement statistics, precision/recall for exact and inferred links, and a measured effect of the 0.55 session rule |
| Policy narrowing | Progent; AgentSpec | task templates, policy diff and impact analysis, solver or equivalent check for expansion, and approval for expansion | a policy update is classified as narrowing or expansion, and every expansion has an approval event and replayable proof |
| Layered semantics | CaMeL; FIDES; AgentDoG | bounded semantic checks over untrusted values, calibrated confidence, versioned annotated tasks, and fail-closed behavior for configured blocking phases | calibration and utility reported on a fixed task set, with no path for a semantic model to widen authority |
| Evidence assurance | evidence model; Tracekit; Agent Flight Recorder; Janus | separate signer and recorder roles, support key rotation, pin public keys in deployment, add a witness or transparency anchor, and bind approval evidence to the effect actually attempted | an offline verifier distinguishes integrity, provenance, temporal existence, approval, and capture claims, and detects a substituted effect |
| Governance mapping | OWASP LLM Top 10 2025; NIST AI RMF 1.0; protocol-threat surveys | map findings and decisions to risk entries and governance functions, generate review reports, and keep the mapping versioned | a report cites the exact events and policy versions behind each claim and states what the record does not prove |
| Evaluation | AgentDojo; ASB; ATBench; fault-injection studies | publish a task-level evaluation protocol with reproducible attacks, utility cost, latency, and raw results | external reruns reproduce the result and compare SafeAgent with an undefended gateway and a competing defense |

## Citation index

| Work | Authors and date | Link | Role here |
| --- | --- | --- | --- |
| Securing and Auditing Long-Horizon LLM Agents: State-Transfer Auditing and Controls in the Agent Harness | Deep Shah, Nehal Kathrotia; Nov 2026 | <https://arxiv.org/abs/2611.23346> | state transfers, audit records, controls |
| Observability for Delegated Execution in Agentic AI Systems | Abhinav Mishra, Kumar Sharad; Jun 2026 | <https://arxiv.org/abs/2606.09692> | delegation identifiability, authority graph |
| AgentSight: System-Level Observability for AI Agents Using eBPF | Yusheng Zheng et al.; Aug 2025 | <https://arxiv.org/abs/2508.02736> | system-level boundary tracing |
| ContextSpy request tracking specification | RimantasZ (project); open-source specification | <https://github.com/RimantasZ/contextspy/blob/main/docs/request-tracking-and-conversations.md> | exact and inferred lineage thresholds |
| S3-DST: Structured Open-Domain Dialogue Segmentation and State Tracking in the Era of LLMs | Sarkar Snigdha Sarathi Das et al.; ACL Findings 2024 | <https://aclanthology.org/2024.findings-acl.891/> | dialogue segmentation and state tracking |
| SkillTide: Managing the Tencent Machine Learning Platform Agent with Evolving Skills | Xiaokai Zhou et al.; Dec 2026 | <https://arxiv.org/abs/2612.04441> | non-contiguous goal segmentation |
| Inducing Task Models from Computer-Use Traces | Yucheng Jiang et al.; Aug 2026 | <https://arxiv.org/abs/2608.20319> | latent task induction from traces |
| AgentDoG: A Diagnostic Guardrail Framework for AI Agent Safety and Security | Dongrui Liu et al.; Jan 2026 | <https://arxiv.org/abs/2601.18491> | 8/14/10 risk taxonomy and ATBench |
| AgentGuard: An Attribute-Based Access Control Framework for Tool-Use LLM-Based Agent | Jiaqi Luo et al.; May 2026 | <https://arxiv.org/abs/2605.28071> | tool-call attributes and policy console |
| AgentSpec: Customizable Runtime Enforcement for Safe and Reliable LLM Agents | Haoyu Wang, Christopher M. Poskitt, Jun Sun; ICSE 2026 | <https://arxiv.org/abs/2503.18666> | runtime rule language |
| Progent: Securing AI Agents with Privilege Control | Tianneng Shi et al.; Apr 2025, revised May 2026 | <https://arxiv.org/abs/2504.11703> | symbolic least privilege and monotonic confinement |
| GuardAgent: Safeguard LLM Agents by a Guard Agent via Knowledge-Enabled Reasoning | Zhen Xiang et al.; ICML 2025 | <https://arxiv.org/abs/2406.09187> | guard agent and generated checks |
| Defeating Prompt Injections by Design | Edoardo Debenedetti et al.; Mar 2025 | <https://arxiv.org/abs/2503.18813> | CaMeL's planner/quarantine separation |
| Securing AI Agents with Information-Flow Control | Manuel Costa et al.; May 2025 | <https://arxiv.org/abs/2505.23643> | FIDES labels and enforceable flow properties |
| Design Patterns for Securing LLM Agents against Prompt Injections | Luca Beurer-Kellner et al.; Jun 2025 | <https://arxiv.org/abs/2506.08837> | six by-construction patterns |
| CAPMAS: Capability-Based Delegation of Privileges in Multi-Agent Systems | Rasmus Moorits Veski et al.; Sep 2026 | <https://arxiv.org/abs/2609.06500> | scoped capability delegation |
| An Evidence Model for Agentic Processes | Arslan Brömme; Sep 2026 | <https://arxiv.org/abs/2609.08481> | evidentiary claims and trust assumptions |
| Tracekit: Tamper-Evident Intent-Reasoning-Action Auditing for AI Agents | Bravish Ghosh; Sep 2026 | <https://arxiv.org/abs/2609.35659> | out-of-band signer and witness verification |
| Agent Flight Recorder: Tamper-Evident Audit Trails with On-Chain Anchoring for Long-Horizon Tool-Using Agents | Laurent Bindschaedler et al.; BCCA 2026 | <https://arxiv.org/abs/2609.01931> | canonical event, Merkle batches, anchoring |
| Janus: Evidence-Before-Effect Sagas and Offline-Verifiable Provenance for Agentic LLMs | Mustafa Arslan; Sep 2026 | <https://arxiv.org/abs/2609.38266> | evidence before effect and substitution failure |
| From Agent Traces to Trust: A Survey of Evidence Tracing and Execution Provenance in LLM Agents | Yiqi Wang et al.; Jun 2026 | <https://arxiv.org/abs/2606.04990> | provenance survey and open gaps |
| SoK: Trust-Authorization Mismatch in LLM Agent Interactions | Guanquan Shi et al.; Dec 2025 | <https://arxiv.org/abs/2512.06914> | trust-authorization mismatch |
| From Prompt Injections to Protocol Exploits: Threats in LLM-Powered AI Agents Workflows | Mohamed Amine Ferrag et al.; ICT Express | <https://arxiv.org/abs/2506.23260> | protocol and tool threat taxonomy |
| AgentDojo: A Dynamic Environment to Evaluate Prompt Injection Attacks and Defenses for LLM Agents | Edoardo Debenedetti et al.; Jun 2024 | <https://arxiv.org/abs/2406.13352> | prompt-injection evaluation environment |
| Agent Security Bench (ASB): Formalizing and Benchmarking Attacks and Defenses in LLM-based Agents | Hanrong Zhang et al.; ICLR 2025 | <https://arxiv.org/abs/2410.02644> | multi-scenario agent attack and defense benchmark |
| OWASP Top 10 for LLM Applications 2025 | OWASP | <https://genai.owasp.org/llm-top-10/> | application risk checklist |
| NIST AI Risk Management Framework 1.0 | NIST | <https://www.nist.gov/itl/ai-risk-management-framework> | governance and risk management reference |

## Code entry points

| Concern | Entry point |
| --- | --- |
| Task, turn and lineage | `internal/lineage`, `internal/ledger`, `internal/state` |
| Content labels and provenance | `internal/ifc`, `internal/observation` |
| Threat taxonomy and detectors | `internal/threat`, `internal/threat/builtin` |
| Policy and decision model | `internal/policy`, `internal/decision`, `internal/pipeline` |
| Capability and approval authority | `internal/capability`, `internal/authority` |
| Evidence and checkpoints | `internal/evidence`, `internal/platform/signing` |

## Related

- [agent guide](README.md)
- [architecture](architecture.md)
- [security](security.md)
- [ifc](ifc.md)
- [capability](capability.md)
- [evidence](evidence.md)
- [Human research overview](../human/research.md)
- [Related systems](../human/landscape.md)
