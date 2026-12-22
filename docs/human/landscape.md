# Related research

[中文](landscape_zh.md) · English

Gateways between agents and model services have become a class of infrastructure in their own right. AxonHub covers multi-provider access and platform capabilities, magpie handles local account and configuration management for many agents, Sub2API distributes and bills subscription quota, and work on agent security includes state-transfer auditing, AgentDoG risk classification, AgentGuard attribute-based access control, Progent privilege control, GuardAgent, and the OWASP and NIST governance frameworks. SafeAgent's primary goal is to make security decisions and keep verifiable records. All four systems address the same underlying problems of protocol normalization, routing and failover, but they differ in unit of analysis, control location and evidence form.

Open-source gateways concentrate on access, cost, and operations, while research concentrates on behavior modeling, risk diagnosis, and runtime constraints; their blind spots are not the same. SafeAgent sits where the two meet: it carries real model and tool traffic through a gateway and uses tasks, policy, and evidence to answer whether that traffic is safe and why a decision was made.

## SafeAgent

SafeAgent is a self-hosted security gateway for agent behavior. It accepts and converts Chat Completions, Responses, Anthropic Messages, and Gemini through one intermediate model, replaces sensitive information before a request leaves the gateway, restores the original values before a response returns to the client, and applies project policy at ingress, action, and release. Each agent execution writes one hash-linked event chain, and each task writes one hash-linked authority chain for approvals, capability grants and delegations; both chains are checkpointed and signed. The console and offline evidence tools read the same record.

SafeAgent treats a task, rather than a single request, as its unit of analysis. The task records model calls, tool calls, context changes, delegation, approvals, tool lifecycle and lineage, from which the system maintains content origin, confidentiality level, capabilities, coverage, and risk. It does not aim at provider breadth, account pooling, or billing, and it does not assume it can observe execution that bypasses the gateway. That boundary determines its scope.

## AxonHub

[AxonHub](https://github.com/looplj/axonhub) is an open-source multi-provider AI gateway and development platform whose goal is to let any SDK call more than a hundred models through one address. It provides a unified model interface, a channel and model catalog, routing and load balancing, failover, cost tracking, RBAC, and request tracing, covering text generation, image generation, reranking, embeddings, and realtime conversation. Request handling has three stages: inbound parsing and normalization, core channel selection and failover, and outbound protocol mapping and format conversion. The whole path leaves traces, metrics, and logs.

SafeAgent borrows its supply-side model and request observability: a provider describes endpoints and capabilities, a channel carries an address, credentials, and limits, a model records the upstream name, type, and price, and a route associates a public model name and aliases with a set of targets selected by priority, client protocol, and weight. AxonHub's trace, however, is organized by request or thread. It is suited to answering where a call went, why it was slow, and what it cost. It does not record delegated agent structure, tool-result attribution, or other state transfers, and its tracing data is not signed evidence for offline verification. SafeAgent extends the unit to the whole task, writes state transfers, content labels, capabilities, and decisions into an event chain, and supports offline evidence bundles. The cost is far narrower provider coverage, multimodal endpoints, realtime conversation, and cost governance than AxonHub.

## magpie

[magpie](https://github.com/yetone/magpie) is a local gateway and agent configuration coordinator for individual developers. It pools the subscriptions and API keys a user already has into a local model pool, provides a unified address for Claude Code, Codex, Gemini CLI, and many other agents, and rewrites each agent's configuration according to the user's choice. One local process acts as gateway, configuration manager, and control plane, supporting bidirectional conversion of the four protocols, routing groups, account failover, usage views, privacy masking, plugins, and gateway middleware. Masking happens before a request leaves the machine: sensitive values are replaced with stable placeholders and restored in response text and tool arguments. Placeholders live in memory, and masking is off by default.

SafeAgent borrows magpie's bidirectional conversion of the four protocols, its deterministic placeholders and streaming restoration, and its local-first deployment. But magpie serves personal use: configuration rewriting happens on the local machine, identity and permission assume a single user, masking is off by default, and there is no project isolation, policy, approval, or verifiable audit chain. SafeAgent keeps control on the network side, so an agent only points its base URL at the gateway and its configuration is not rewritten; projects, keys, project membership, and policy form a multi-tenant boundary. The cost is that SafeAgent offers no subscription pool, agent configuration management, local model orchestration, or personal usage view.

## Sub2API

[Sub2API](https://github.com/Wei-Shaw/sub2api) is an AI API gateway platform for distributing and reselling subscription quota. It pools upstream subscription accounts or API keys from Claude, OpenAI, Gemini, Grok, and similar providers, issues platform keys to downstream users, and handles authentication, billing, grouping, rate limiting, concurrency, scheduling, and request forwarding. It provides an administrative dashboard, user and group management, balances and subscriptions, usage reports, and a simple mode for individuals or internal teams; the backend is written in Go, the frontend in Vue 3, persistence uses PostgreSQL, and Redis handles caching and cross-instance coordination. When a request enters the gateway, the platform selects an upstream by group and account availability, quota, concurrency, and scheduling policy, then forwards it using the upstream protocol. Protocol conversion is mostly pairwise, with Responses acting as a hub on some paths, and usage and operational errors are recorded separately.

SafeAgent borrows Sub2API's layering of accounts, groups, models, and routes, along with its priority- and weight-based target selection. But Sub2API's records serve reconciliation and operations, not security decisions: they are not a tamper-evident hash-linked chain and do not model content origin, tool actions, or state transfers. Its account-sharing model also carries upstream terms-of-service risk. SafeAgent does no account pooling, billing, or resale. It positions the gateway as an internal security boundary, records security events and decisions, and uses hash-linked chains, signed checkpoints, and evidence bundles for later verification. The cost is that SafeAgent does not solve subscription cost sharing and offers no billing or operational features.

## Side-by-side comparison

| Dimension | SafeAgent | AxonHub | magpie | Sub2API |
| --- | --- | --- | --- | --- |
| Positioning | agent behavior security gateway | multi-provider AI gateway | local multi-agent gateway | subscription quota distribution |
| Unit of analysis | one task | request, trace, or thread | one call, grouped by session | one request, by user and group |
| Control point | three online gates and project policy | channel selection, balancing, routing | local gateway, config, routing groups | group scheduling, quota, billing |
| Protocol strategy | one intermediate model for four formats | unified request representation | four-format conversion | pairwise, Responses as a hub |
| Audit and evidence | hash-linked event chain, signed checkpoints, evidence bundle | traces, metrics, and logs | local usage records, masking view | usage, billing, and operations logs |
| Data persistence | single persistent store | relational database and ORM | local files and memory | relational database and cache |
| Main trade-off | security and verifiability over coverage | coverage and observability | personal convenience | commercial distribution |

## State-transfer auditing and online controls

[Securing and Auditing Long-Horizon LLM Agents: State-Transfer Auditing and Controls in the Agent Harness](https://arxiv.org/abs/2611.23346) is the most direct theoretical source for SafeAgent's task model. The paper observes that long-horizon agent failures tend to occur at state transfers. A transfer may admit unchecked content, such as indirect prompt injection or an unverified memory write; it may rewrite state lossily, such as context compaction dropping a user constraint or memory consolidation stripping source authority; or it may restore state incompletely, such as a workspace rollback leaving cache state alive on the inference server. The paper places an audit point at each transfer boundary, requires the harness to emit a minimal hash-chained record, separates low-cost deterministic checks from model-based semantic checks, and uses the same records for fault attribution and runtime controls, including least-privilege capabilities, replay-resistant authorization, information flow control, obligation monitoring, and transactional recovery. The authors evaluate the approach on 240 multi-step fault-injection tasks and report microsecond deterministic overhead.

SafeAgent adopts this structure: a task as the unit, state transfers as atomic events, an event chain ordered and hashed with signed checkpoints, content labels, capabilities, coverage, and risk derived from events, three online gates for deterministic control, and an evidence bundle carrying execution and authority events, content references, policy version, approvals, and a state snapshot for offline verification. The paper implements the method as harness middleware; SafeAgent turns the observable part into a deployable gateway and console so that agents need no SDK or harness integration. The gap is observational: SafeAgent sees only traffic through the gateway, cannot reconnect a client that sends no history or native identifier, and cannot prove that the recorder omitted nothing. It makes this uncertainty explicit through coverage and capture gaps, but recorder identity attestation and a labeled lineage benchmark are not complete.

## Diagnostic guardrails and risk taxonomy

[AgentDoG: A Diagnostic Guardrail Framework for AI Agent Safety and Security](https://arxiv.org/abs/2601.18491) focuses on risk diagnosis rather than a single block. It builds a three-dimensional taxonomy from risk source, failure mode, and real-world harm, and publishes a fine-grained benchmark, ATBench, together with diagnostic guardrail models. The models do more than return a binary safe or unsafe label: they attempt to identify the root cause of an unsafe action and explain behavior that looks safe but is unreasonable. AgentDoG is released in 4B, 7B, and 8B variants across the Qwen and Llama families.

SafeAgent uses this three-axis structure for finding classification, so a finding carries source, failure-mode, and harm labels. It does not train its own guardrail model and does not make semantic judgment the default path: deterministic invariants and detectors run first, and an optional decision model can add a veto to an already-allowed tool call. This makes decisions reproducible and reduces dependence on model judgment, but semantic coverage is narrower, deterministic detectors mainly cover known patterns, and the decision model cannot replace a full semantic guardrail. Versioned annotated tasks, confidence calibration, and policy templates are needed to widen semantic coverage without giving up deterministic evidence.

## Attribute-based access control for tool calls

[AgentGuard: An Attribute-Based Access Control Framework for Tool-Use LLM-Based Agent](https://arxiv.org/abs/2605.28071) approaches tool-call risk through access control. The system separates a client from a server: the agent side integrates a small SDK that sends identity, session, role, tool attributes, arguments, and target to the control service before each tool call, while the server configures declarative policy through a visual interface and uses rule-based detection, LLM-assisted detection, and manual verification to allow, deny, or refer a call for review. The client enforces the decision, and the control service manages multiple agent sessions and an audit view.

SafeAgent and AgentGuard take similar policy inputs: caller identity, tool attributes, target, call trace, and existing findings, with approval and manual review as possible outcomes. The difference is where control sits. AgentGuard needs the agent framework to integrate its SDK and can intercept every tool call inside that framework. SafeAgent places control at a network gateway, so agents need no code changes, but any tool execution that bypasses the gateway falls outside its observation. Gateway-side control lowers integration cost and stays protocol-agnostic; the price is that bypassed tool calls rely on the evidence that reaches the gateway and coverage shows a gap. Improvements include richer lineage evidence, bringing external tool execution into the event chain, policy templates and impact analysis, and turning insufficient coverage into stricter default policy.

## Privilege control and monotonic confinement

[Progent: Securing AI Agents with Privilege Control](https://arxiv.org/abs/2504.11703) represents privilege as a security policy of symbolic rules over tool names and arguments. Every tool call is checked against the policy by a deterministic procedure, enforcing least privilege. Instead of requiring every rule to be written by hand, Progent has an LLM generate an initial policy from the user's task and propose updates during execution. An SMT solver classifies each update as a narrowing or an expansion: narrowing applies automatically, while expansion requires explicit approval. The agent's effective action space can therefore only shrink without approval, a property the paper calls monotonic confinement. The authors evaluate attack resistance on AgentDojo and ASB and demonstrate practicality in LangChain and the OpenAI Agents SDK.

SafeAgent adopts approval binding, capability attenuation, enforcement at the action boundary, and explicit human decisions for expanded authority, but not LLM-generated policy or SMT-based narrowing/expansion checks. Policy is written as declarative rules by operators, approvals are event sequences validated by the record layer, and the decision path is fixed. The advantage is a clear policy origin, a fixed evaluation path, and a complete evidence chain; the disadvantage is that policy maintenance depends on experts, adapts poorly to new tasks, and cannot formally prove that policy only narrows. A later step could add task-driven policy generation, solver checks for expansion, and approval for expansion to the policy lifecycle, while keeping deterministic execution and signed records.

## Guard agents and knowledge-enabled reasoning

[GuardAgent: Safeguard LLM Agents via Knowledge-Enabled Reasoning](https://arxiv.org/abs/2406.09187) uses a separate guard agent to check whether a target agent's actions satisfy a safety requirement. The guard agent analyzes the safety request and produces a task plan, then maps the plan to executable guardrail code. An LLM provides reasoning, a memory module stores experience from earlier tasks, and code execution makes the check deterministic. The paper evaluates the approach on healthcare access control and web-agent safety benchmarks and reports guardrail accuracy of about 98% and 83%, respectively.

SafeAgent's optional decision model is related but much narrower. It answers one authorization question about whether a pending tool call is authorized by the task and the user's instructions, can only add a block to an allowed call, and cannot release a call blocked by deterministic policy. The gateway records the veto, confidence, and rule id, and does not store the model prompt or output. SafeAgent does not introduce a separate guard agent or let a model generate executable checks, because that would add attack surface, latency, and irreproducibility. Future work can add bounded semantic checks and bind model judgments to evidence locations, provided the principle that a model may only add restrictions is preserved.

## Risk checklists and governance frameworks

The [OWASP Top 10 for LLM Applications](https://genai.owasp.org/llm-top-10/) provides an application-level risk checklist, and the [NIST AI Risk Management Framework](https://www.nist.gov/itl/ai-risk-management-framework) provides a framework for governing, mapping, measuring, and managing risk. Neither is a concrete runtime architecture for agents, but both can guide an organization in writing policy, assigning responsibility, and evaluating evidence. SafeAgent's policy, approval, audit, and evidence design can work alongside both: policy corresponds to controls, tasks and findings to measurement and monitoring, and evidence bundles to audit and traceability. The current version does not map findings to OWASP entries or NIST functions and provides no compliance report templates. That is a useful future direction, but having logs should not be equated with meeting a compliance requirement.

## Design trade-offs and improvements

SafeAgent's design rests on three choices: a task rather than a single request as the unit of analysis, a gateway rather than an agent SDK as the control point, and a hash-linked, checkpointed event chain rather than ordinary logs as the record. The three support one another: the task supplies the context a decision needs, the gateway makes control independent of a particular agent framework, and the event chain keeps a decision reviewable after the fact. The loop below connects collection, control, review, and policy adjustment.

```mermaid
flowchart LR
    Traffic["Model requests and tool calls"] --> Gates["Ingress / action / release checks"]
    Gates --> Ledger[("Signed task ledger")]
    Ledger --> Console["Console and risk review"]
    Ledger --> Evidence["Offline evidence bundles"]
    Console --> Policy["Policy and approval changes"]
    Policy --> Gates
```

With the task as the unit, the system records not only requests and responses but also context assembly and compaction, delegation, approvals, tool lifecycle and lineage. A tool call can then be checked against the content it consumed and the capabilities it holds. The cost is more events and heavier storage and collection than request logs, and it requires the client to send enough history or native identifiers for the gateway to reconnect a task.

With the gateway as the control point, an agent only changes its base URL, no SDK integration is required, and policy, approval, and key management happen in one place. The cost is that tool execution bypassing the gateway cannot be intercepted and depends on the evidence that reaches the gateway. With the event chain as the record, decisions, evidence, and tasks share one dataset, and signatures and checkpoints let later verification run without the gateway database. The cost is a longer write path and more complex querying and archiving for long tasks.

| Design dimension | Current choice | Rationale | Main cost | Improvement |
| --- | --- | --- | --- | --- |
| Unit | one task | combined actions and state transfers need context | more events, storage, and integration | lineage coverage constraints |
| Control point | gateway-side enforcement | no agent code changes; policy in one place | execution bypassing the gateway is invisible | bring external execution into the event chain, tighten coverage |
| Record | hash-linked event chain and signed checkpoints | traceable decisions, offline-verifiable evidence | longer write path, heavy long-task queries | more efficient storage and long-task querying, data retention and archiving, and external audit integration |
| Decision path | deterministic first, model veto only | reproducible results, no model expansion of authority | limited semantic coverage | bounded semantic checks, benchmark and calibration |
| Policy source | operator-written declarative rules | clear origin, fixed decision path | expert-dependent, expansion hard to verify | templates, diff analysis, solver checks and approval |
| Supply scope | the protocols and endpoints security requires | clear trust boundary, controllable implementation | narrower provider and multimodal coverage | expand the capability catalog without weakening the decision path |

The [architecture roadmap](architecture.md#evolution-roadmap) lists the scope and expected effects of these changes.
