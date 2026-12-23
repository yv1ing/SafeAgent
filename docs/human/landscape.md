# Related systems

[中文](landscape_zh.md) · English

Gateways between agents and model services have become a class of infrastructure in their own right. AxonHub covers multi-provider access and platform capabilities, magpie handles local account and configuration management for many agents, and Sub2API distributes and bills subscription quota. SafeAgent's primary goal is to make security decisions and keep verifiable records. All four systems address the same underlying problems of protocol normalization, routing and failover, but they differ in unit of analysis, control location and evidence form.

Open-source gateways concentrate on access, cost, and operations, while research concentrates on behavior modeling, risk diagnosis, and runtime constraints; their blind spots are not the same. SafeAgent sits where the two meet: it carries real model and tool traffic through a gateway and uses tasks, policy, and evidence to answer whether that traffic is safe and why a decision was made. The academic research behind those choices is covered in [Research foundations](research.md); this page compares the systems that solve adjacent problems.

## SafeAgent

SafeAgent is a self-hosted security gateway for agent behavior. It accepts and converts Chat Completions, Responses, Anthropic Messages, and Gemini through one intermediate model, replaces sensitive information before a request leaves the gateway, restores the original values before a response returns to the client, and applies project policy at ingress, action, and release. Each agent execution writes one hash-linked event chain, and each task writes one hash-linked authority chain for approvals, capability grants and delegations; both chains are checkpointed and signed. The console and offline evidence tools read the same record.

SafeAgent uses one task as its unit of analysis. The task records model calls, tool calls, context changes, delegation, approvals, tool lifecycle and lineage, from which the system maintains content origin, confidentiality level, capabilities, coverage, and risk. It does not aim at provider breadth, account pooling, or billing, and it does not assume it can observe execution that bypasses the gateway. That boundary determines its scope.

## AxonHub

[AxonHub](https://github.com/looplj/axonhub) is an open-source multi-provider AI gateway and development platform whose goal is to let any SDK call more than a hundred models through one address. It provides a unified model interface, a channel and model catalog, routing and load balancing, failover, cost tracking, RBAC, and request tracing, covering text generation, image generation, reranking, embeddings, and realtime conversation. Request handling has three stages: inbound parsing and normalization, core channel selection and failover, and outbound protocol mapping and format conversion. The whole path leaves traces, metrics, and logs.

SafeAgent borrows its supply-side model and request observability: a provider describes endpoints and capabilities, a channel carries an address, credentials, and limits, a model records the upstream name, type, and price, and a route associates a public model name and aliases with a set of targets selected by priority, client protocol, and weight. AxonHub's trace, however, is organized by request or thread. It is suited to answering where a call went, why it was slow, and what it cost. It does not record delegated agent structure, tool-result attribution, or other state transfers, and its tracing data is not signed evidence for offline verification. SafeAgent extends the unit to the whole task, writes state transfers, content labels, capabilities, and decisions into an event chain, and supports offline evidence bundles. The trade-off is a narrower scope than AxonHub: provider coverage, multimodal endpoints, realtime conversation, and cost governance.

## magpie

[magpie](https://github.com/yetone/magpie) is a local gateway and agent configuration coordinator for individual developers. It pools the subscriptions and API keys a user already has into a local model pool, provides a unified address for Claude Code, Codex, Gemini CLI, and many other agents, and rewrites each agent's configuration according to the user's choice. One local process acts as gateway, configuration manager, and control plane, supporting bidirectional conversion of the four protocols, routing groups, account failover, usage views, privacy masking, plugins, and gateway middleware. Masking happens before a request leaves the machine: sensitive values are replaced with stable placeholders and restored in response text and tool arguments. Placeholders live in memory, and masking is off by default.

SafeAgent borrows magpie's bidirectional conversion of the four protocols, its deterministic placeholders and streaming restoration, and its local-first deployment. Magpie is intended for personal use: configuration rewriting happens on the local machine, identity and permission assume a single user, masking is off by default, and there is no project isolation, policy, approval, or verifiable audit chain. SafeAgent keeps control on the network side, so an agent only points its base URL at the gateway and its configuration is not rewritten; projects, keys, project membership, and policy form a multi-tenant boundary. The cost is that SafeAgent offers no subscription pool, agent configuration management, local model orchestration, or personal usage view.

## Sub2API

[Sub2API](https://github.com/Wei-Shaw/sub2api) is an AI API gateway platform for distributing and reselling subscription quota. It pools upstream subscription accounts or API keys from Claude, OpenAI, Gemini, Grok, and similar providers, issues platform keys to downstream users, and handles authentication, billing, grouping, rate limiting, concurrency, scheduling, and request forwarding. It provides an administrative dashboard, user and group management, balances and subscriptions, usage reports, and a simple mode for individuals or internal teams; the backend is written in Go, the frontend in Vue 3, persistence uses PostgreSQL, and Redis handles caching and cross-instance coordination. When a request enters the gateway, the platform selects an upstream by group and account availability, quota, concurrency, and scheduling policy, then forwards it using the upstream protocol. Protocol conversion is mostly pairwise, with Responses acting as a hub on some paths, and usage and operational errors are recorded separately.

SafeAgent borrows Sub2API's layering of accounts, groups, models, and routes, along with its priority- and weight-based target selection. Sub2API's records serve reconciliation and operations and do not support security decisions: they do not form a tamper-evident hash-linked chain and do not model content origin, tool actions, or state transfers. Its account-sharing model also carries upstream terms-of-service risk. SafeAgent does no account pooling, billing, or resale. It positions the gateway as an internal security boundary, records security events and decisions, and uses hash-linked chains, signed checkpoints, and evidence bundles for later verification. The cost is that SafeAgent does not solve subscription cost sharing and offers no billing or operational features.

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

## Academic research

Research on agent security spans runtime guardrails, information-flow control, least-privilege delegation, task lineage, state-transfer auditing, risk diagnosis, and offline evidence. These lines of work ask different questions and make different assumptions about where control sits. [Research foundations](research.md) covers the problem background, adopted design, design differences, and open problems; the [agent research reference](../agent/research.md) provides the paper-by-paper analysis and implementation mapping.

## Design trade-offs and improvements

SafeAgent's design rests on three choices: the task as the unit of analysis, gateway-side control, and a hash-linked event chain with signed checkpoints. The three support one another: the task supplies the context a decision needs, the gateway makes control independent of a particular agent framework, and the event chain keeps a decision reviewable after the fact. The loop below connects collection, control, review, and policy adjustment.

```mermaid
flowchart LR
    Traffic["Model requests and tool calls"] --> Gates["Ingress / action / release checks"]
    Gates --> Ledger[("Signed task ledger")]
    Ledger --> Console["Console and risk review"]
    Ledger --> Evidence["Offline evidence bundles"]
    Console --> Policy["Policy and approval changes"]
    Policy --> Gates
```

With the task as the unit, the record covers requests and responses along with context assembly and compaction, delegation, approvals, tool lifecycle and lineage. A tool call can then be checked against the content it consumed and the capabilities it holds. The cost is more events and heavier storage and collection than request logs, and it requires the client to send enough history or native identifiers for the gateway to reconnect a task.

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
