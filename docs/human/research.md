# Research foundations

[中文](research_zh.md) · English

Agent-security research addresses three connected questions: whether a model can distinguish instructions from data, whether a long task's state remains traceable, and how authority passes across steps and delegation. SafeAgent responds with tasks, gateway-side control, and verifiable records. This page summarizes the research, design trade-offs, and remaining limits.

The paper-by-paper account, including mechanisms, reported results, and known limits, is in the [agent research reference](../agent/research.md). Related gateway products are compared in [Related systems](landscape.md).

## Background

A language model receives a prompt and returns text. An agent also reads files, visits web pages, calls tools, modifies external state, and delegates work to subagents. Once an action has external effects, a model error can cause material harm, and the boundary between instructions and data becomes harder to maintain. A web page or tool result may contain text phrased like an instruction, and the model cannot reliably distinguish it from ordinary content.

Long-running tasks introduce a second problem. Context is compacted, memory is written and merged, files are rolled back, and subagents return summaries. A constraint introduced by the user may disappear during these steps while each individual request remains plausible. Reviewing only the final conversation usually cannot establish where the constraint was lost, where content originated, or which approval covered an action.

Authority control raises a third problem. A file read, an external send, and a retry may each comply with policy while their combination exceeds the user's authorization. Static roles and per-request checks do not describe the delegation chain or establish whether an earlier approval still applies to the action about to execute.

## Research directions

**Guardrails and access control.** This line of work considers where a policy check belongs between an agent and its tools. AgentGuard routes each tool call through a lightweight client to a central policy service that returns an allow, deny, or review decision. AgentSpec describes runtime rules with a trigger, a condition, and an enforcement action. GuardAgent uses a separate guard agent to compile a safety request into executable checks. Progent has a model draft and revise a least-privilege policy, then uses a solver to classify changes as narrowing or expansion. The systems differ in integration method, but each requires the decision to use the concrete tool call and its context.

**Information flow and least privilege.** Related work treats untrusted text as data whose influence on actions and outbound channels must be constrained. CaMeL separates a trusted planner from a model that reads untrusted content and tracks capabilities on values. FIDES attaches integrity and confidentiality labels to values and lets a planner retain disallowed results in labeled variables until a tool needs them. Research on design patterns begins with the agent's organization so that untrusted input cannot control consequential steps. CAPMAS applies least privilege to delegation: a subagent receives a narrower, verifiable grant, and the user's full identity and permissions do not pass down the chain.

**Observability, lineage, and task boundaries.** This direction concerns the visibility of an agent's actual behavior. AgentSight observes model traffic and operating-system activity from outside the application and correlates the two streams. Research on delegated execution shows that an ordinary trace cannot identify the delegation of an event unless that context is bound at execution time. State-transfer auditing places audit points at state movements across context, memory, environment, and inference server, where constraints are often lost. Session-segmentation research addresses interrupted and resumed tasks and asks how to separate goals from turns. SafeAgent's lineage resolver draws on the ContextSpy open-source specification, which separates exact provider links from inferred links and leaves ambiguous matches unresolved.

**Diagnosis, evidence, and governance.** Post-incident audit research examines what a record can establish. AgentDoG organizes risk by source, failure mode, and real-world harm, and trains models to produce diagnostic information for a trajectory in addition to a safety verdict. Recent audit systems place hash chains, signed bundles, external witnesses, and anchors outside the operator's database. The evidence-model literature distinguishes several kinds of proof: a hash shows that content was not modified, a signature identifies the signer, and an external anchor shows that a commitment existed at a particular time. None of these mechanisms alone establishes that an action was authorized, captured completely, or effective. OWASP and NIST provide risk and governance vocabularies for organizing these questions; both are governance frameworks and do not define a runtime architecture.

Evaluation practice has developed alongside the research. AgentDojo, Agent Security Bench, and ATBench turn prompt injection, tool misuse, memory poisoning, and trajectory diagnosis into repeatable evaluations. Protocol security work catalogs attacks on MCP and inter-agent interfaces. Both areas require an explicit threat model and a reproducible measurement method; a single example is insufficient evidence.

## Adopted design

SafeAgent uses the task as its unit of analysis. A task may contain multiple turns, parallel agent instances, delegations, tool calls, approvals, and failures, so the record preserves context beyond a single request. Events mark state transfers and decisions; content references carry integrity, confidentiality, taint, and provenance; each finding traces back to the event and content that produced it.

The control point is the network gateway. An existing agent only needs a new base address; its code remains unchanged, and policy, approvals, and credentials are managed in one place. Deterministic rules run first, with the model as an optional addition that can only veto an allowed action. Sensitive values are replaced before leaving the gateway and restored before returning to the client. Each task has a hash-linked authority chain for approvals, capability grants, and delegation, and each agent instance has a hash-linked event chain; checkpoints for both carry signatures. After export, a reviewer can check an evidence bundle without the gateway database.

Observability does not equal enforcement. SafeAgent displays coverage, capture gaps, unresolved lineage, and findings in the console, and does not treat missing data as evidence of safety.

The gateway is designed for organizations that cannot modify every agent, need consistent policy across model protocols, or must explain after an incident why an action was authorized. It records content origin, authority, decisions, and gaps together for later review. Sandboxes, endpoint security, model safety training, and an agent design that keeps untrusted content out of consequential decisions remain separate requirements.

## Design differences

CaMeL and FIDES change planning and value handling inside an agent process. SafeAgent cannot apply such changes to an arbitrary client and only attaches labels and decisions to traffic crossing the gateway. This reduces integration cost and avoids framework coupling; the trade-off is that the gateway cannot observe how a model preserves a constraint internally or observe tool execution that bypasses the network boundary.

Progent and similar systems can generate policy with a model or analyze policy changes with a solver. SafeAgent leaves policy authoring to operators and records approvals and capability grants as explicit events. The decision path is easier to inspect and replay, but policy maintenance depends on expert judgment, and the system cannot formally prove that a change only removes permissions.

Audit systems such as Tracekit and Agent Flight Recorder place signing or anchoring outside the audited process. SafeAgent signs with a key held by the gateway and has no third-party witness or public anchor. The evidence bundle detects modifications made after export by a party without the signing key. A verifier must pin the gateway public key out of band to establish the evidence producer. The system does not guarantee that a compromised gateway cannot rewrite its own records.

The gateway reconstructs lineage from traffic; the agent does not declare a verifiable task assignment. Provider links provide strong evidence, while content overlap and session hints remain evidence that can be wrong. SafeAgent preserves uncertain assignments as unresolved and allows administrators to correct the displayed view. The signed record remains unchanged, and inferred links are not recorded as confirmed facts.

## Open problems

Coverage is the primary problem. The gateway can observe only traffic that reaches it, and local records cannot prove that no events occurred outside the system. Stronger coverage claims require incorporating host tool execution into the record, proving recorder identity, and establishing an inventory of expected events independent of observed events.

Delegation has a similar gap. The gateway currently infers delegation from prompts, session identifiers, and content overlap, while research indicates that delegation membership is better bound when execution begins. Evaluating an improvement requires a labeled task-lineage benchmark covering resumed goals and parallel subagents, so that results show whether it improves accuracy or merely relocates errors.

Semantic coverage remains incomplete. Deterministic detectors are reproducible and mainly recognize known patterns; models can discover new patterns but are difficult to calibrate and may allow actions when unavailable. A viable direction keeps the deterministic path and adds bounded semantic checks with explicit uncertainty.

Policy maintenance, evidence trust, and evaluation remain incomplete. Model-generated policy requires templates and impact analysis; stronger evidence claims require key separation, rotation, and an external witness; comparing security benefit with cost requires a public task-level adversarial evaluation. The [research roadmap](../agent/research.md#research-roadmap) lists the work and acceptance signals.

## Further reading

| Theme | Representative work | What it contributes |
| --- | --- | --- |
| Long-horizon state | [State-Transfer Auditing and Controls in the Agent Harness](https://arxiv.org/abs/2611.23346) | audit points at state boundaries and controls built on them |
| Delegation | [Observability for Delegated Execution](https://arxiv.org/abs/2606.09692) | why delegation cannot be recovered from ordinary traces alone |
| Observation | [AgentSight](https://arxiv.org/abs/2508.02736) | system-level tracing of model intent and host actions |
| Task boundaries | [S3-DST](https://aclanthology.org/2024.findings-acl.891/) and [SkillTide](https://arxiv.org/abs/2612.04441) | dialogue segmentation and resumed goals |
| Tool access control | [AgentGuard](https://arxiv.org/abs/2605.28071), [AgentSpec](https://arxiv.org/abs/2503.18666), [GuardAgent](https://arxiv.org/abs/2406.09187) | runtime rules and guard services |
| Least privilege | [Progent](https://arxiv.org/abs/2504.11703) and [CAPMAS](https://arxiv.org/abs/2609.06500) | narrowing policies and attenuating delegation |
| Information flow | [CaMeL](https://arxiv.org/abs/2503.18813), [FIDES](https://arxiv.org/abs/2505.23643), [Design Patterns](https://arxiv.org/abs/2506.08837) | labels, quarantine, and by-construction resistance |
| Risk diagnosis | [AgentDoG](https://arxiv.org/abs/2601.18491) | source, failure-mode, and harm taxonomy |
| Evidence and audit | [Evidence Model](https://arxiv.org/abs/2609.08481), [Tracekit](https://arxiv.org/abs/2609.35659), [Agent Flight Recorder](https://arxiv.org/abs/2609.01931), [Janus](https://arxiv.org/abs/2609.38266) | trust assumptions, separation of signer, anchoring, evidence before effect |
| Surveys and governance | [Agent Traces to Trust](https://arxiv.org/abs/2606.04990), [OWASP LLM Top 10](https://genai.owasp.org/llm-top-10/), [NIST AI RMF](https://www.nist.gov/itl/ai-risk-management-framework) | open problems, risk vocabulary, and governance |
