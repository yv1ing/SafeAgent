<h1 align="center">SafeAgent</h1>

<p align="center"><strong>让每一条 Agent 行为任务都可审计、可控制、可验证</strong></p>

<p align="center">中文 · <a href="README.md">English</a></p>

SafeAgent 是一个面向 Agent 行为管控、可自主托管的安全网关，位于 Agent 客户端与模型服务商之间。网关基于统一的中间数据模型实现 Chat Completions、Responses、Anthropic Messages 和 Gemini 四种常见格式的双向流式转换，并在数据流转过程中无感完成数据脱敏，将敏感信息限制在网关边界内、避免外传至模型服务商。针对消息请求、工具调用、任务委派等场景，网关支持基于规则策略的在线审查，及时干预危险动作，并以一条任务为建模单元，还原模型请求、工具调用、任务委派等事件，构建出一份可追溯、可回放的行为任务账本，通过规则引擎和可选的决策模型进行研判，确定长周期、长链路的 Agent 行为是否存在安全风险。

<p align="center"><img src="docs/human/assets/console-trajectory.png" alt="轨迹详情：事件时间线、发现与采集覆盖度" width="860"></p>

---

## 设计背景

Agent 应用系统进入生产环境后，通常面临以下三类问题：

- **模型接口差异**：不同模型供应商的接口格式在字段定义、工具调用等内容上存在较大差异，业务中每接入一个新的模型服务均需额外维护一组适配器，导致系统维护开销不断增加。
- **敏感信息外泄**：用户提示词、工具调用结果等内容中可能包含客户资料、内部标识或系统凭据等敏感信息，缺少数据边界时，敏感信息将会外泄至模型服务商，无法保证数据安全。
- **行为难以追溯**：长周期、长链路任务中，Agent 行为往往局部合法，但难以识别多次组合动作以及跨会话动作叠加后产生的实质性后果是否仍然合法，Agent 行为边界模糊。

## 核心能力

SafeAgent 内置统一的中间数据模型，在同一个请求的处理流程中完成协议转换、数据脱敏、安全检查与任务分析。

1. 通过统一的中间数据模型，在网关的出入口分别按照 Chat Completions、Responses、Anthropic Messages 和 Gemini 四种格式进行编解码，使得四种格式之间能够两两配对、实现双向流式转换。
2. 客户端请求到达网关后，检测器根据规则匹配识别原始消息中的敏感数据项，命中的内容将被替换为带有语义的唯一标识符，确保模型理解语义的同时，敏感信息不会外泄，响应返回后根据映射表还原实际内容，脱敏过程对客户端完全透明。
3. 网关内置细粒度的事件捕获机制，精准识别 Agent 的模型请求、工具调用、执行结果、任务委派等行为事件，构建出一份可追溯、可回放的行为任务账本，支持基于规则引擎和可选的决策模型，对 Agent 的复杂组合动作进行风险研判。

## 行为建模

SafeAgent 以一个任务为建模单元，并且不要求客户端改造：每个 Agent 实例拥有一条签名事件链，记录模型请求、工具调用、执行结果、上下文组装、委派、审批和工具结果归属；任务把这些链聚合起来，因此恢复的任务、并行子 Agent 与未观测的工具调用仍然可以区分。每次模型调用或工具调用在实例中形成一个动作区间，事件之间的内容来源、数据流向、授权关系与委派边共同构成安全分析的对象。

每个事件除了记录行为本身，还会携带用于安全判断的语义。内容标记其来源的可信程度与机密级别、动作标记其可能作用的对象。网关沿着事件链路计算内容的来源、动作的权限范围，以及尚未履行的义务与采集覆盖度，检查不可信内容是否在缺少审批的情况下进入会改变外部状态的动作、私有内容是否流向公开去向、任务委派是否扩大了权限范围等安全风险。

在线关卡以事件及其关系作为输入，对模型请求、待执行的工具调用和即将离开网关的响应分别作出判定。检查产生的发现、判定与证据都指向具体事件及其输入内容引用，风险判断因此可以回溯到具体的状态转移。

## 工作方式

```mermaid
flowchart TB
    Client["Agent 客户端"] -->|"模型请求"| Auth["认证与请求分类"]
    Auth --> Redact["敏感信息替换"]
    Redact --> Ingress["入口检查<br/>规则与检测"]
    Ingress --> Route["路由选择与协议转换"]
    Route -->|"上游请求"| Provider["模型服务商"]

    Provider -->|"响应"| Stream["响应处理<br/>文本与工具分流"]
    Stream -->|"文本与推理"| Release["发布检查<br/>内容检查与敏感值还原"]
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

模型服务商返回响应后，网关对响应中的文本内容、工具调用等执行发布检查，依据检测结果与项目策略决定放行还是阻断。检查通过后，网关依据本次调用的脱敏映射表还原原始内容，再发送至客户端。完整的工具调用暂存在网关中，等待动作检查作出放行、阻断或转交审批的判定。获准放行的工具调用将被下发、由 Agent 侧执行，执行结果作为新的输入再次经过入口检查，通过后才会进入后续下一轮次的模型调用。

## 快速开始

### 使用 Docker 运行

- Docker Engine

复制示例配置。在 `config.toml` 中将 `listen` 设为 `0.0.0.0:8080`、`database_url` 指向 `postgres`，用 `openssl rand -base64 32` 生成 `instance_key`；使用明文 HTTP 访问时再将 `secure_cookies` 设为 `false`：

```sh
cp config.example.toml config.toml
docker compose -f docker-compose.prod.yml up -d
```

查看网关日志：

```sh
docker compose -f docker-compose.prod.yml logs safeagent
```

### 从源码构建

- Go ≥ 1.27.4
- Node.js ≥ 22
- GNU Make
- PostgreSQL 17

依次执行以下命令：

```sh
make deps
cp config.example.toml config.toml   # 填写 database_url 与 instance_key
make build
build/bin/safeagent -config config.toml serve
```

首次启动时，系统将初始化数据库并在日志输出随机的初始管理员密码。访问 <http://127.0.0.1:8080/console/> 完成管理员设置；在控制台中连接供应商、创建路由并签发 Agent 密钥后，Agent 即可通过网关地址访问模型。

完整步骤见[快速上手](docs/human/getting-started_zh.md)。

## 测试评估

验收在单台 8 核 Linux 主机上运行 testenv。上游使用 DeepSeek 的三条渠道（Chat Completions、Responses 与 Anthropic Messages，模型均为 `deepseek-flash`）。四个 Agent CLI（Claude Code 2.1.337、Codex 0.174.0、Gemini CLI 0.72.1 与 Pi 1.8.0）分别覆盖四种协议格式。

| 结果      | 数值                                                                                                |
| --------- | --------------------------------------------------------------------------------------------------- |
| 必选套件  | 19/19 通过，汇总报告判定为通过                                                                      |
| 协议矩阵  | 24 个单元共 697 项检查：576 通过、121 可选跳过、0 失败                                              |
| Agent CLI | 20 条路由、38 个工具与 44 个场景通过；必需检查全部通过，另有 6 个可选工具与 5 个可选场景跳过        |
| 性能基准  | 12 个原生场景 × 300 次请求、24 个跨格式单元 × 60 次请求；5,112 次网关调用，全部按主路径完成         |
| 本地性能  | 13 个场景；p95/p99、首 token、吞吐、扩展、内存与 goroutine 预算全部通过；并发从 1 到 8 扩展 3.38 倍 |
| 证据      | 审计 6,151 条任务，54 条进行中，0 失败；19 个浏览器页面、100 次流量调用、0 失败                     |

### 协议转换矩阵

矩阵将 4 种客户端格式、3 条渠道和 2 种流式模式组合成 24 个单元，每个单元执行同一组 29 项检查，覆盖文本、历史、工具、脱敏、用量、缓存、推理、长上下文、流式边界、媒体、结构化输出与错误处理。

| 客户端格式         | lab-chat（JSON） | lab-responses（JSON） | lab-messages（JSON） | lab-chat（流式） | lab-responses（流式） | lab-messages（流式） |
| ------------------ | ---------------- | --------------------- | -------------------- | ---------------- | --------------------- | -------------------- |
| openai_chat        | 24/29            | 23/29                 | 24/29                | 25/29            | 24/29                 | 25/29                |
| openai_responses   | 24/29            | 24/29                 | 26/29                | 25/29            | 26/29                 | 27/29                |
| anthropic_messages | 24/29            | 24/29                 | 25/29                | 26/29            | 24/29                 | 26/29                |
| google_gemini      | 22/29            | 20/29                 | 21/29                | 22/29            | 21/29                 | 23/29                |

每个有效用例均通过。121 项跳过来自客户端或渠道本身不具备的能力，主要是缓存标记、服务端工具与推理回放。

### Agent CLI

四个 CLI 以各自的原生协议覆盖所有已配置路由，并完成 MCP、技能、命令、hooks、结构化输出、图片、并行工具、推理连续性、子 Agent 与 16 轮长会话等深度场景。必需检查全部通过。四个长会话都达到 16 轮阈值，并满足套件的峰值与累计输入要求，压缩覆盖率也达到阈值。

| 客户端      | 版本    | 原生格式           | 路由 | 工具            | 场景            |
| ----------- | ------- | ------------------ | ---- | --------------- | --------------- |
| Claude Code | 2.1.337 | Anthropic Messages | 5/5  | 13 通过         | 13 通过、1 跳过 |
| Codex       | 0.174.0 | Responses          | 5/5  | 5 通过、3 跳过  | 9 通过、2 跳过  |
| Gemini CLI  | 0.72.1  | Gemini             | 5/5  | 10 通过、3 跳过 | 11 通过、2 跳过 |
| Pi          | 1.8.0   | Chat Completions   | 5/5  | 10 通过         | 11 通过         |

可选跳过来自客户端不具备的能力，原因保存在 Agent 证据中。

### 性能基准测试

基准在同一轮内交替调用直连与网关。每个原生场景 300 次测量请求、并发数为 8、预热 2 次、输出上限 512 token，按每 8 次一组交错执行；12 个场景覆盖三种渠道上的文本 JSON、文本流式、长上下文与工具调用。跨格式抽样把每种客户端格式发往每种渠道格式各 60 次，覆盖两种流式模式。

| 格式      | 文本 JSON p95 | 文本流式 p95 | 长上下文 p95 | 工具调用 p95 | p95 差值       | 直连 p95     | 并发 |
| --------- | ------------- | ------------ | ------------ | ------------ | -------------- | ------------ | ---- |
| chat      | 1,091 ms      | 1,001 ms     | 1,151 ms     | 1,252 ms     | −76 至 +171 ms | 921–1,127 ms | 8    |
| responses | 1,079 ms      | 1,002 ms     | 1,132 ms     | 1,199 ms     | +64 至 +192 ms | 887–1,054 ms | 8    |
| messages  | 996 ms        | 1,082 ms     | 1,121 ms     | 1,257 ms     | +88 至 +223 ms | 859–1,103 ms | 8    |

![各基准场景直连与网关 p95 对比](docs/human/assets/benchmark-latency.svg)

24 个跨格式单元均以 60/60 请求通过，每个请求都返回非空回答，p95 在 813–1,120 ms 之间。每个原生场景的审计计数覆盖全部测量与预热请求。整轮包含 3,600 次原生请求、3,600 次直连请求与 1,440 次跨格式请求，连同预热共 5,112 次网关调用；所有场景都使用主目标并在首次尝试完成。网关峰值 RSS 53 MB、增长 11 MB、CPU 166 秒、峰值并发 8 个；整轮耗时 1,073 秒，消耗输入 1,926,900 token、输出 36,900 token。

### 本地性能

本地套件针对确定性的故障上游运行 13 个场景。严格模式以差值的 90% 置信上界加 50 ms 采样余量判定 p95、p99 与首 token 开销；下表给出点估计。

| 场景               | 并发 |      p95 |      p99 | p95 90% CI     | 直连 p95 | p95 开销 | req/s |
| ------------------ | ---: | -------: | -------: | -------------- | -------: | -------: | ----: |
| chat-json          |    1 | 108.0 ms | 122.1 ms | 104.3–111.2 ms |   0.6 ms | 107.4 ms |  10.2 |
| chat-json-c8       |    8 | 119.4 ms | 140.9 ms | 115.1–132.2 ms |   0.9 ms | 118.5 ms |  34.4 |
| chat-stream-c8     |    8 | 120.0 ms | 123.5 ms | 117.1–122.9 ms |   1.2 ms | 118.8 ms |  34.2 |
| responses-json-c8  |    8 | 123.2 ms | 129.6 ms | 121.1–128.3 ms |   0.9 ms | 122.2 ms |  33.9 |
| messages-stream-c8 |    8 | 123.6 ms | 124.8 ms | 122.2–124.7 ms |   1.1 ms | 122.5 ms |  33.4 |
| chat-large         |    8 | 159.5 ms | 181.5 ms | 151.6–162.2 ms |   3.9 ms | 155.6 ms |  26.4 |
| tool-large         |    8 | 249.8 ms | 292.8 ms | 241.9–271.1 ms |   6.9 ms | 242.9 ms |  16.6 |
| stream-large       |    8 | 131.8 ms | 143.9 ms | 130.5–138.2 ms |   2.0 ms | 129.8 ms |  31.0 |
| plain              |    8 | 128.5 ms | 162.0 ms | 123.0–161.9 ms |   0.9 ms | 127.6 ms |  32.4 |
| redaction          |    8 | 122.0 ms | 126.8 ms | 119.9–124.3 ms |   0.9 ms | 121.1 ms |  33.6 |
| policy             |    8 | 124.8 ms | 152.4 ms | 123.0–127.6 ms |   1.1 ms | 123.6 ms |  32.4 |
| chat-to-messages   |    8 | 169.9 ms | 232.6 ms | 141.0–219.2 ms |        − |        − |  56.9 |
| chat-idle          |    1 | 1,205 ms |        − | −              |        − |        − |     − |

并发 8 相对并发 1 扩展 3.38 倍。脱敏与策略路径的开销保持在 30 ms 特性预算内，空闲上游在 1,205 ms 内返回错误。网关内存增长 38.1 MB、goroutine 增长 26 个（11 到 37），均在 128 MB 与 128 个的上限内；峰值 RSS 68.4 MB。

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
