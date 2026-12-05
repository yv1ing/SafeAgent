<h1 align="center">SafeAgent</h1>

<p align="center"><strong>让每一条 Agent 行为轨迹都可审计、可控制、可验证</strong></p>

<p align="center">中文 · <a href="README.md">English</a></p>

SafeAgent 是一个面向 Agent 行为管控、可自主托管的安全网关，位于 Agent 客户端与模型服务商之间。网关基于统一的中间数据模型实现 Chat Completions、Responses、Anthropic Messages 和 Gemini 四种常见格式的双向流式转换，并在数据流转过程中无感完成数据脱敏，将敏感信息限制在网关边界内、避免外传至模型服务商。针对消息请求、工具调用、任务委派等场景，网关支持基于规则策略的在线审查，及时干预危险动作，并以一条任务轨迹为建模单元，还原模型请求、工具调用、任务委派等事件，构建出一份可追溯、可回放的行为轨迹账本，通过规则引擎和可选的决策模型进行研判，确定长周期、长链路的 Agent 行为是否存在安全风险。

<p align="center"><img src="docs/human/assets/console-trajectory.png" alt="轨迹详情：事件时间线、发现与采集覆盖度" width="860"></p>

---

## 设计背景

Agent 应用系统进入生产环境后，通常面临以下三类问题：

- **模型接口差异**：不同模型供应商的接口格式在字段定义、工具调用等内容上存在较大差异，业务中每接入一个新的模型服务均需额外维护一组适配器，导致系统维护开销不断增加。
- **敏感信息外泄**：用户提示词、工具调用结果等内容中可能包含客户资料、内部标识或系统凭据等敏感信息，缺少数据边界时，敏感信息将会外泄至模型服务商，无法保证数据安全。
- **行为难以追溯**：长周期、长链路任务中，Agent 行为往往局部合法，但难以识别多次组合动作以及跨会话动作叠加后产生的实质性后果是否仍然合法，Agent 行为边界模糊。

## 核心能力

SafeAgent 内置统一的中间数据模型，在同一个请求的处理流程中完成协议转换、数据脱敏、安全检查与轨迹分析。

1. 通过统一的中间数据模型，在网关的出入口分别按照 Chat Completions、Responses、Anthropic Messages 和 Gemini 四种格式进行编解码，使得四种格式之间能够两两配对、实现双向流式转换。
2. 客户端请求到达网关后，检测器根据规则匹配识别原始消息中的敏感数据项，命中的内容将被替换为带有语义的唯一标识符，确保模型理解语义的同时，敏感信息不会外泄，响应返回后根据映射表还原实际内容，脱敏过程对客户端完全透明。
3. 网关内置细粒度的事件捕获机制，精准识别 Agent 的模型请求、工具调用、执行结果、任务委派等行为事件，构建出一份可追溯、可回放的行为轨迹账本，支持基于规则引擎和可选的决策模型，对 Agent 的复杂组合动作进行风险研判。

## 行为建模

SafeAgent 以一条任务轨迹为建模单元，将 Agent 的模型请求、工具调用、执行结果、上下文组装与压缩、记忆读写、任务委派、审批和回滚等状态转移事件追加到同一条事件链条上，覆盖任务从开始到结束的完整过程。每次模型调用或工具调用在轨迹中形成一个动作区间，事件之间的内容来源、数据流向与授权关系共同构成安全分析的对象。

每个事件除了记录行为本身，还会携带用于安全判断的语义。内容标记其来源的可信程度与机密级别、动作标记其可能作用的对象。网关沿着事件链路计算内容的来源、动作的权限范围，以及尚未履行的义务与采集覆盖度，检查不可信内容是否在缺少审批的情况下进入会改变外部状态的动作、私有内容是否流向公开去向、任务委派是否扩大了权限范围等安全风险。

在线关卡以事件及其关系作为输入，对模型请求、待执行的工具调用和即将离开网关的响应分别作出判定。检查产生的发现、判定与证据都指向具体事件及其输入片段，风险判断因此可以回溯到具体的状态转移。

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

    Auth -.-> Ledger[("轨迹账本")]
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

使用单台 8 核 Linux 主机运行 testenv 完成完整测试。上游基于 DeepSeek 配置三条渠道（Chat Completions、Responses 与 Anthropic Messages，模型均为 `deepseek-flash`），未配置 Gemini 上游。使用四个 Agent CLI（Claude Code、Codex、Gemini CLI 与 Pi）分别覆盖四种协议格式。

| 结果      | 数值                                                                                                         |
| --------- | ------------------------------------------------------------------------------------------------------------ |
| 必选套件  | 19/19 通过                                                                                                   |
| 协议矩阵  | 24 个单元共 697 项检查：576 通过、121 可选跳过、0 失败；p50 908 ms、p95 2,177 ms                             |
| Agent CLI | 113 次运行（20 路由、44 工具、49 场景）；74/74 必需检查通过；492 次调用；输入 14,676,928 / 输出 58,767 token |
| 性能基准  | 12 个场景 × 300 次请求、并发 8；5,112 次网关调用；1 次限流降级、1 次重试                                     |
| 本地性能  | 13 个场景、961 次请求；p95 开销 71–213 ms；并发从 1 到 8 扩展 3.83 倍                                        |
| 证据      | 审计 17,319 条轨迹、0 失败；19 个浏览器页面、100 次流量调用、0 失败                                          |

### 协议转换矩阵

![协议矩阵：各客户端格式、渠道与流式模式下的通过数与 p95 延迟](docs/human/assets/protocol-matrix.svg)

矩阵将 4 种客户端格式、3 条渠道和 2 种流式模式组合成 24 个单元，每个单元跑同一组 29 项检查，覆盖文本、历史、工具、脱敏、用量、缓存、推理、长上下文、流式边界、媒体、结构化输出与错误处理。

| 客户端格式         | lab-chat（JSON） | lab-responses（JSON） | lab-messages（JSON） | lab-chat（流式） | lab-responses（流式） | lab-messages（流式） |
| ------------------ | ---------------- | --------------------- | -------------------- | ---------------- | --------------------- | -------------------- |
| openai_chat        | 24/29 · 2.46 s   | 25/29 · 1.50 s        | 24/29 · 1.66 s       | 24/29 · 1.58 s   | 25/29 · 2.05 s        | 25/29 · 1.84 s       |
| openai_responses   | 24/29 · 2.61 s   | 25/29 · 1.45 s        | 24/29 · 2.51 s       | 26/29 · 1.48 s   | 25/29 · 2.63 s        | 26/29 · 1.69 s       |
| anthropic_messages | 25/29 · 2.31 s   | 25/29 · 1.52 s        | 23/29 · 2.38 s       | 24/29 · 1.75 s   | 25/29 · 2.10 s        | 26/29 · 2.03 s       |
| google_gemini      | 22/29 · 1.37 s   | 22/29 · 1.75 s        | 20/29 · 1.53 s       | 21/29 · 2.02 s   | 22/29 · 2.49 s        | 23/29 · 1.38 s       |

跳过全部来自客户端或渠道本身不具备的能力，主要包括缓存标记、服务端工具、推理回放等。有效用例共记录 429 条转换损失，其中丢弃扩展字段 126 个、丢弃字段 115 个、合成 item id 95 个、剥离或未验证签名 57 个。

### Agent CLI

四个 CLI 以各自的原生协议跑遍所有已配置路由，并完成 MCP、技能、命令、hooks、结构化输出、图片、并行工具、推理连续性、子 Agent 与 16 轮长会话等深度场景。套件记录 20 条路由、74 个必需工具与场景检查、44 次场景运行通过，另有 5 个可选场景和 6 个可选工具跳过。有 1 个场景在重试后通过。

| 客户端      | 版本    | 原生格式           | 路由 | 必需工具 | 可选工具 | 场景  | 调用 | token 输入/输出    | 推理 token |
| ----------- | ------- | ------------------ | ---- | -------- | -------- | ----- | ---- | ------------------ | ---------- |
| Claude Code | 2.1.333 | Anthropic Messages | 5/5  | 11/11    | 2/2      | 14/14 | 133  | 3,889,252 / 12,221 | 3,064      |
| Codex       | 0.172.0 | Responses          | 5/5  | 5/5      | 0/3      | 9/11  | 126  | 3,258,723 / 30,468 | 9,214      |
| Gemini CLI  | 0.71.1  | Gemini             | 5/5  | 10/10    | 0/3      | 10/13 | 113  | 3,724,427 / 9,581  | 1,313      |
| Pi          | 1.7.0   | Chat Completions   | 5/5  | 10/10    | 0/0      | 11/11 | 120  | 3,804,526 / 6,497  | 561        |

![Agent 深度交互矩阵](docs/human/assets/agent-matrix.svg)

16 轮长会话的峰值输入分别为 Claude 269,744、Codex 110,096、Gemini 132,789、Pi 146,634 token；四个 CLI 都触发了压缩，Claude、Codex 与 Pi 还成功分叉并保留了前 8 个标记。Codex 没有 headless 技能与命令，MCP 与子 Agent 仍受特性门控；Gemini 没有 headless 分叉与经过验证的思考开关；Pi 没有命令、hooks 与内置子 Agent。11 项可选跳过的原因记录在 Agent 证据中。

### 性能基准测试

基准在同一轮内交替调用直连与网关。每个原生场景 300 次测量请求、并发数为 8、预热 2 次、输出上限 512 token，按每 8 次一组交错执行；12 个场景覆盖三种渠道上的文本 JSON、文本流式、长上下文与工具调用。跨格式抽样把每种客户端格式发往每种渠道格式各 60 次，覆盖两种流式模式。

| 格式      | 文本 JSON p95 | 文本流式 p95 | 长上下文 p95 | 工具调用 p95 | p95 差值       | 直连 p95    | 并发                 |
| --------- | ------------- | ------------ | ------------ | ------------ | -------------- | ----------- | -------------------- |
| chat      | 849 ms        | 828 ms       | 953 ms       | 958 ms       | +30 至 +71 ms  | 757–921 ms  | 8（重试 1 次）       |
| responses | 806 ms        | 829 ms       | 917 ms       | 1036 ms      | −39 至 +170 ms | 680–1075 ms | 8                    |
| messages  | 946 ms        | 933 ms       | 920 ms       | 1064 ms      | +38 至 +178 ms | 819–908 ms  | 4/8（一次 429 降级） |

![各基准场景直连与网关 p95 对比](docs/human/assets/benchmark-latency.svg)

24 个跨格式单元均以 60/60 请求通过，无失败、无空回答，p95 在 709–1,030 ms 之间。12 个原生场景的审计计数都与测量加预热次数精确一致。网关峰值 RSS 51.1 MB、增长 6.2 MB、CPU 100.1 秒、峰值并发 8 个；整轮耗时 1,106 秒。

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
| [架构设计](docs/human/architecture_zh.md)    | 信任边界、请求处理、协议转换、模型供给与轨迹 |
| [同类研究](docs/human/landscape_zh.md)       | AxonHub、magpie、Sub2API、相关论文与标准     |
| [开发指南](docs/agent/README.md)             | 代码地图、核心约束与工程流程                 |

## 致谢

感谢 [Linux.do](https://linux.do/) 站点及其社区为项目开发和交流提供支持。

## 许可证

[Apache License 2.0](LICENSE)
