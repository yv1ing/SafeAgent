<h1 align="center">SafeAgent</h1>

<p align="center"><strong>让每项 Agent 任务都可审计、可控制、可验证</strong></p>

<p align="center">中文 · <a href="README.md">English</a></p>

SafeAgent 是一个面向 Agent 行为管控、可自主托管的安全网关，位于 Agent 客户端与模型服务商之间。统一中间数据模型负责 Chat Completions、Responses、Anthropic Messages 与 Gemini 四种格式的双向流式转换，并在转发前按项目规则替换命中的敏感信息。基于规则的项目策略在线审查消息、工具调用与任务委派，在危险动作执行前及时干预。网关以任务为单位建模，把模型请求、工具调用、任务委派等事件还原成可追溯、可回放的账本，再通过规则引擎与可选的决策模型判断长周期、长链路行为是否带来安全风险。

<p align="center"><img src="docs/human/assets/console-session.png" alt="Codex 长会话的时间线与工具调用详情" width="860"></p>

---

## 设计背景

Agent 系统上线后通常面临三类问题：

- 不同模型服务商的**接口格式**在字段定义和工具调用方式上各有差异。逐一适配会增加业务系统的维护成本。
- 用户提示词和工具结果可能包含客户资料、内部标识或系统凭据。直接转发这些内容可能造成**敏感信息外泄**。
- 跨会话执行的操作**难以追溯**。即使 Agent 的每一步操作都符合权限要求，仅凭单次请求记录也很难判断组合起来是否超出了授权范围。

## 核心能力

SafeAgent 用统一中间数据模型，在同一个请求流程中完成协议转换、脱敏、安全检查与任务分析。

1. 在网关出入口分别编解码 Chat Completions、Responses、Anthropic Messages 与 Gemini，使四种格式可以两两配对，完成双向流式转换。
2. 网关按项目规则把命中的敏感信息替换为带有语义的占位符。响应中出现相应占位符时，网关根据本次调用的映射表还原原值。
3. 网关捕获模型请求、工具调用、执行结果、任务委派等行为事件，构建一份可追溯、可回放的账本，并通过规则引擎与可选的决策模型研判复杂组合动作。

## 行为建模

SafeAgent 以一个任务为建模单元，并且不要求客户端改造：每个 Agent 实例拥有一条哈希事件链，记录模型请求、工具调用、执行结果、上下文组装、委派和工具结果归属；每个任务另有一条哈希授权链，记录审批、能力授予与委派，两条链的检查点都带签名。任务把这些链聚合起来，因此恢复的任务、并行子 Agent 与未观测的工具调用仍然可以区分。每次模型调用或工具调用在实例中形成一个动作区间，事件之间的内容来源、数据流向、授权关系与委派边共同构成安全分析的对象。

同一项目、同一 Agent 密钥下，网关可以跨会话追溯工具调用的输入来源和授权依据。工具参数与先前工具结果中的特征值相同时，控制台会列出相关调用，供调查人员核对。取值相同并不足以合并任务或继承授权。

每个事件除了记录行为本身，还会携带用于安全判断的语义。内容标记其来源的可信程度与机密级别、动作标记其可能作用的对象。网关沿着事件链路计算内容的来源、动作的权限范围，以及尚未履行的义务与采集覆盖度，检查不可信内容是否在缺少审批的情况下进入会改变外部状态的动作、私有内容是否流向公开去向、任务委派是否扩大了权限范围等安全风险。

在线检查以事件及其关系作为输入，对模型请求、待执行的工具调用和即将离开网关的响应分别作出判定。检查产生的发现、判定与证据都指向具体事件及其输入内容引用，风险判断因此可以回溯到具体的状态转移。

## 工作方式

```mermaid
flowchart TB
    Client["Agent 客户端"] -->|"模型请求"| Auth["认证与请求分类"]
    Auth --> Redact["敏感信息替换"]
    Redact --> Ingress["入口检查<br/>规则与检测"]
    Ingress --> Route["路由选择与协议转换"]
    Route -->|"上游请求"| Provider["模型服务商"]

    Provider -->|"响应"| Stream["响应处理<br/>文本与工具分流"]
    Stream -->|"文本与推理"| Release["发布检查<br/>敏感值还原与内容检查"]
    Stream -->|"完整工具调用"| Action["动作检查<br/>策略、审批与决策模型"]

    Action -->|"放行工具调用"| Tool["Agent 侧工具执行"]
    Tool -->|"工具结果"| Ingress
    Release -->|"响应"| Client

    Auth -.-> Ledger[("任务账本")]
    Redact -.-> Ledger
    Ingress -.-> Ledger
    Route -.-> Ledger
    Stream -.-> Ledger
    Action -.-> Ledger
    Release -.-> Ledger
```

Agent 客户端发起的模型请求均经由网关转发。请求到达网关后，网关先校验 Agent 密钥并完成请求分类，识别其中的敏感信息并将命中的内容替换为带有语义的唯一标识符，随后执行入口检查。入口检查核对请求中的消息内容、工具定义与调用参数，以及新附带的工具结果，依据项目策略与检测结果决定阻断还是放行，并记录检查结果。请求通过入口检查后，网关根据对外模型名解析路由，将请求转换为目标渠道使用的协议并转发至模型服务商。

模型返回响应后，网关先还原脱敏值，再执行发布检查。启用流式预审时，检查范围限于预审窗口内的文本。工具调用须等参数完整并通过动作检查后才会下发。客户端执行工具后，随下一轮请求回传结果，网关在转发前再次执行入口检查。

## 快速开始

### 使用 Docker 运行

```sh
cp config.example.toml config.toml
```

在 `config.toml` 中将 `listen` 设为 `0.0.0.0:8080`，将 `database_url` 的主机名改为 `postgres`。按[快速上手](docs/human/getting-started_zh.md)配置数据库密码、加密密钥和容器内的签名密钥路径。仅在本地使用明文 HTTP 时将 `secure_cookies` 设为 `false`。

```sh
docker compose -f docker-compose.prod.yml up -d
docker compose -f docker-compose.prod.yml logs safeagent
```

### 从源码构建

- Go ≥ 1.27.5
- Node.js ≥ 22
- GNU Make
- PostgreSQL 17

```sh
make deps
cp config.example.toml config.toml   # 填写 database_url、encryption_key 与签名密钥
make build
build/bin/safeagent -config config.toml serve
```

首次启动时，系统将初始化数据库并在日志输出随机的初始管理员密码。访问 <http://127.0.0.1:8080/console/> 完成管理员设置；在控制台中连接供应商、创建路由并签发 Agent 密钥后，Agent 即可通过网关地址访问模型。

## 测试评估

验收于 2026 年 12 月 14 日在 `testenv/` 实验室运行。上游为 DeepSeek 的三条渠道（Chat Completions、Responses 与 Anthropic Messages，模型均为 `deepseek-flash`）。四个 Agent CLI（Claude Code 2.1.346、Codex 0.177.4、agy CLI 1.5.30 与 Pi 1.10.0）分别覆盖四种协议格式。

| 结果      | 数值                                                                                                |
| --------- | --------------------------------------------------------------------------------------------------- |
| 必选套件  | 19/19 通过                                                                                          |
| 协议矩阵  | 24 个单元与 1 项调用分类检查共 697 项，575 通过、122 可选跳过、0 失败                               |
| Agent CLI | 20 条路由、34 个工具与 44 个场景通过；必需检查全部通过，另有 5 个可选工具与 4 个可选场景跳过        |
| 性能基准  | 12 个原生场景 × 300 次请求、24 个跨格式单元 × 60 次请求；5,112 次网关调用，无降级                   |
| 本地性能  | 13 个场景共 75 项检查全部通过                                                                       |
| 证据      | 7,140 个任务关闭后全部通过核验，浏览器验收覆盖 19 个页面、100 条调用记录                            |

### 协议转换矩阵

矩阵将 4 种客户端格式、3 条渠道和 2 种流式模式组合成 24 个单元，每个单元执行同一组 29 项检查，覆盖文本、历史、工具、脱敏、用量、缓存、推理、长上下文、流式边界、媒体、结构化输出与错误处理。

| 客户端格式         | lab-chat（JSON） | lab-responses（JSON） | lab-messages（JSON） | lab-chat（流式） | lab-responses（流式） | lab-messages（流式） |
| ------------------ | ---------------- | --------------------- | -------------------- | ---------------- | --------------------- | -------------------- |
| openai_chat        | 24/29            | 23/29                 | 25/29                | 26/29            | 24/29                 | 25/29                |
| openai_responses   | 24/29            | 24/29                 | 26/29                | 26/29            | 25/29                 | 26/29                |
| anthropic_messages | 24/29            | 24/29                 | 24/29                | 26/29            | 25/29                 | 25/29                |
| google_gemini      | 21/29            | 20/29                 | 21/29                | 23/29            | 21/29                 | 22/29                |

每个有效用例均通过。122 项跳过来自客户端或渠道本身不具备的能力，主要是缓存标记、服务端工具与推理回放。

![各客户端、渠道与流式模式下的协议覆盖和用例 p95 耗时（含重试）](docs/human/assets/protocol-matrix.svg)

### Agent CLI

四个 CLI 以各自的原生协议覆盖所有已配置路由，并运行各自支持的深度场景：MCP 工具、技能、命令、hooks、结构化输出、图片、并行工具、推理连续性、子 Agent 与 16 轮长会话。必需检查全部通过。四个长会话均达到 16 轮，满足峰值与累计输入要求，必需的压缩覆盖检查也通过。另有 5 个可选工具与 4 个可选场景跳过。

| 客户端      | 版本    | 原生格式           | 路由 | 必需工具 | 场景  |
| ----------- | ------- | ------------------ | ---- | -------- | ----- |
| Claude Code | 2.1.346 | Anthropic Messages | 5/5  | 11       | 14/14 |
| Codex       | 0.177.4 | Responses          | 5/5  | 5        | 9/11  |
| agy CLI     | 1.5.30  | Gemini             | 5/5  | 7        | 11/12 |
| Pi          | 1.10.0  | Chat Completions   | 5/5  | 10       | 10/11 |

四个客户端的长会话共记录 165 次模型生成，其中 160 次关联到前序调用。96 次工具调用均匹配到客户端回传的结果。跨会话专项另用 6 次请求验证了 3 个任务之间的关联、权限隔离与证据核验。

![各 CLI 的能力覆盖](docs/human/assets/agent-matrix.svg)

### 性能基准测试

基准在每个区块内交替调用直连与网关。每个原生场景 300 次测量请求、并发数为 8、预热 2 次、输出上限 512 token，按每 8 次一组交错执行；12 个场景覆盖三种渠道上的文本 JSON、文本流式、长上下文与工具调用。跨格式抽样把每种客户端格式发往每种渠道格式各 60 次，覆盖两种流式模式。

| 格式      | 文本 JSON p95 | 文本流式 p95 | 长上下文 p95 | 工具调用 p95 | p95 差值       | 直连 p95       | 并发 |
| --------- | ------------- | ------------ | ------------ | ------------ | -------------- | -------------- | ---- |
| chat      | 950 ms        | 1,120 ms     | 1,346 ms     | 1,285 ms     | +21 至 +175 ms | 921–1,325 ms   | 8    |
| responses | 1,131 ms      | 1,147 ms     | 1,285 ms     | 1,340 ms     | −17 至 +187 ms | 1,116–1,153 ms | 8    |
| messages  | 1,258 ms      | 1,195 ms     | 1,309 ms     | 1,332 ms     | +89 至 +259 ms | 999–1,229 ms   | 8    |

![各基准场景直连与网关 p95 对比](docs/human/assets/benchmark-latency.svg)

原生场景中，直连与网关两侧各有 3,600 次测量请求，全部成功。网关侧含预热与跨格式请求共 5,112 次调用，均有审计记录，每次调用均只对应一条已完成且带用量的记录。24 组跨格式测试的 1,440 次测量均返回非空正文。全部 36 组基准测试均未触发重试或降低并发数。

### 本地性能

本地性能测试使用确定性模拟上游，13 个场景共 75 项检查全部通过。Chat Completions 非流式文本场景的并发数从 1 增至 8 时，网关吞吐量由每秒 11.22 次请求增至每秒 34.40 次请求。

下表保留上一版的本地性能基准，供对照。

| 场景               | 并发 |      p95 |      p99 | p95 90% CI     | 直连 p95 | p95 开销 | req/s |
| ------------------ | ---: | -------: | -------: | -------------- | -------: | -------: | ----: |
| chat-json          |    1 | 107.3 ms | 139.9 ms | 104.4–113.6 ms |   0.8 ms | 106.5 ms |  9.86 |
| chat-json-c8       |    8 | 126.3 ms | 133.3 ms | 124.4–128.5 ms |   0.8 ms | 125.4 ms | 32.03 |
| chat-stream-c8     |    8 | 123.5 ms | 143.7 ms | 122.5–130.1 ms |   1.8 ms | 121.7 ms | 32.70 |
| responses-json-c8  |    8 | 124.5 ms | 176.3 ms | 123.1–135.5 ms |   0.9 ms | 123.6 ms | 32.55 |
| messages-stream-c8 |    8 | 125.1 ms | 126.1 ms | 122.2–125.6 ms |   1.2 ms | 123.9 ms | 32.81 |
| chat-large         |    8 | 206.3 ms | 219.3 ms | 203.7–219.3 ms |   4.1 ms | 202.1 ms | 19.83 |
| tool-large         |    8 | 302.1 ms | 306.9 ms | 293.4–303.3 ms |   6.7 ms | 295.3 ms | 13.87 |
| stream-large       |    8 | 133.8 ms | 138.8 ms | 131.8–138.5 ms |   2.1 ms | 131.8 ms | 30.50 |
| plain              |    8 | 128.1 ms | 133.7 ms | 126.3–132.4 ms |   1.0 ms | 127.1 ms | 31.72 |
| redaction          |    8 | 127.1 ms | 129.9 ms | 124.6–129.8 ms |   0.9 ms | 126.1 ms | 32.00 |
| policy             |    8 | 131.5 ms | 145.4 ms | 128.0–137.9 ms |   1.1 ms | 130.4 ms | 31.12 |
| chat-to-messages   |    8 | 175.8 ms | 223.0 ms | 149.1–201.2 ms |        − |        − | 55.84 |
| chat-idle          |    1 | 1,193 ms |        − | −              |        − |        − |     − |

该基准中，并发 8 相对并发 1 扩展 3.25 倍。脱敏与策略路径的开销保持在 30 ms 特性预算内，空闲上游在 1,193 ms 内返回错误。网关内存增长 40.1 MB、goroutine 增长 14 个（12 到 26），均在 128 MB 与 128 个的上限内；峰值 RSS 89.1 MB。

## 截图示例

<table>
  <tr>
    <td align="center"><a href="docs/human/assets/console-monitor.png"><img src="docs/human/assets/console-monitor.png" width="480" alt="监控"></a></td>
    <td align="center"><a href="docs/human/assets/console-overview.png"><img src="docs/human/assets/console-overview.png" width="480" alt="项目总览"></a></td>
  </tr>
  <tr>
    <td align="center"><a href="docs/human/assets/console-calls.png"><img src="docs/human/assets/console-calls.png" width="480" alt="调用列表"></a></td>
    <td align="center"><a href="docs/human/assets/console-call.png"><img src="docs/human/assets/console-call.png" width="480" alt="调用详情"></a></td>
  </tr>
  <tr>
    <td align="center"><a href="docs/human/assets/console-trajectory.png"><img src="docs/human/assets/console-trajectory.png" width="480" alt="轨迹详情"></a></td>
    <td align="center"><a href="docs/human/assets/console-redaction.png"><img src="docs/human/assets/console-redaction.png" width="480" alt="脱敏规则"></a></td>
  </tr>
</table>

## 文档链接

| 文档                                         | 内容                                         |
| -------------------------------------------- | -------------------------------------------- |
| [快速上手](docs/human/getting-started_zh.md) | 启动网关，配置供应商、路由和 Agent 密钥      |
| [架构设计](docs/human/architecture_zh.md)    | 信任边界、请求处理、协议转换、模型供给与任务 |
| [同类研究](docs/human/landscape_zh.md)       | AxonHub、magpie、Sub2API、相关论文与标准     |
| [开发指南](docs/agent/README.md)             | 代码地图、核心约束与工程流程                 |

## 致谢

感谢 [Linux.do](https://linux.do/) 站点及其社区为项目开发和交流提供支持。

## 许可证

[Apache License 2.0](LICENSE)
