# 快速上手

中文 · [English](getting-started.md)

本指南从一份代码副本开始，启动网关、完成控制台初始化，并发出第一个 Agent 请求。

## 准备

使用 Docker 运行只需要 Docker Engine；从源码构建还需要 Go 1.27.5 或更新版本、Node.js 22 或更新版本、GNU Make，以及 PostgreSQL 17（需提前创建数据库）。

## 配置

复制示例配置：

```sh
cp config.example.toml config.toml
```

用 `openssl rand -base64 32` 生成并填写 `encryption_key`；再用 `openssl genpkey -algorithm ED25519 -out signing.pem` 与 `openssl pkey -in signing.pem -pubout -out signing.pub` 生成签名密钥对，让 `signing_key_file` 与 `signing_public_file` 指向这两个文件，并将 `signing_key_id` 设为写入检查点的密钥标识。然后按下面的 Docker 或源码方式设置其余取值。

> `encryption_key` 必须是 32 字节的标准 base64，用于加密渠道凭据与内容对象；Ed25519 私钥用于签名检查点与证据包，且文件不能对其他用户可读。两者都要备份：加密密钥丢失后已保存的内容无法解密；签名密钥丢失后无法再用该身份签发新的证明，但已有证据包仍可用其携带的公钥核验。

仅在通过明文 HTTP 访问控制台时将 `secure_cookies` 设为 `false`；其他环境应使用 HTTPS，并保持默认的 `true`。

## 使用 Docker 运行

使用 Docker 运行会同时启动 PostgreSQL 与网关。

在 `config.toml` 中设置以下值：

```toml
listen = "0.0.0.0:8080"
database_url = "postgres://safeagent:change-me@postgres:5432/safeagent?sslmode=disable"
secure_cookies = false
```

compose 文件会将 8080 端口发布到所有网络接口；启动前请修改 `docker-compose.prod.yml` 与 `database_url` 中的数据库密码。同时把签名密钥文件挂载到容器内配置的路径，并确保容器用户可读，且私钥仍只对属主可读。

启动整套服务：

```sh
docker compose -f docker-compose.prod.yml up -d
```

停止服务使用 `docker compose -f docker-compose.prod.yml down`。

## 从源码构建

安装依赖：

```sh
make deps
```

在本机运行时，保持示例的环回 `listen` 与 `database_url`，并在明文 HTTP 下将 `secure_cookies` 设为 `false`。

构建并启动网关：

```sh
make build
build/bin/safeagent -config config.toml serve
```

## 初始化控制台

首次针对空数据库启动时，服务会初始化数据库，并在日志中输出一次管理员账号与密码；使用 Docker 时，可运行 `docker compose -f docker-compose.prod.yml logs safeagent` 查看。控制台地址为 <http://127.0.0.1:8080/console/>。

登录后按提示修改密码并创建项目。新项目默认启用全部内置脱敏检测器，策略为空。

供应商、渠道与模型属于全局配置；路由、密钥、策略与脱敏规则属于项目。

## 连接供应商

在供应商页面选择预置供应商，或添加自定义供应商并填写基础地址与 API 密钥，然后执行模型发现并导入端点返回的模型。向导会创建供应商、渠道、凭据与模型；凭据加密保存，之后只显示末尾几位。

端点位于私有网络时，需要在渠道上允许访问私有网络。

## 创建路由

在项目的“模型路由”页面创建路由。路由名称就是 Agent 在 `model` 字段中发送的名称；每个目标选择一个渠道与一个模型，并设置优先级与权重。优先级数值越小越先尝试；同一优先级内优先选择支持客户端协议的目标，其余按权重选择。

同一路由的目标必须使用相同类型的模型；路由会优先选择支持客户端协议的目标。

## 签发密钥并接入 Agent

在项目的“Agent 密钥”页面签发密钥。完整密钥只在签发时显示。

| Agent 协议         | 基础地址                   | 密钥位置                            |
| ------------------ | -------------------------- | ----------------------------------- |
| Chat Completions   | `http://127.0.0.1:8080/v1` | `Authorization: Bearer <key>`       |
| Responses          | `http://127.0.0.1:8080/v1` | `Authorization: Bearer <key>`       |
| Anthropic Messages | `http://127.0.0.1:8080`    | `x-api-key: <key>`                  |
| Gemini             | `http://127.0.0.1:8080`    | `x-goog-api-key: <key>`，或 `?key=` |

多数客户端支持自定义基础地址，Claude Code、Codex、agy CLI 与普通 HTTP 客户端均可接入。客户端不需要任何改造：网关从请求内容和客户端已有的原生标识中推断任务与 Agent 实例。

## 发送第一个请求

```sh
curl http://127.0.0.1:8080/v1/chat/completions \
  -H "Authorization: Bearer <agent-key>" \
  -H "Content-Type: application/json" \
  -d '{"model":"public-model","messages":[{"role":"user","content":"hello"}]}'
```

请求会显示在项目的“调用记录”和“任务”页面，任务详情包含覆盖度、发现与事件时间线。发送包含邮箱地址的提示词可以验证脱敏：上游收到占位符，客户端收到原值，任务中记录一个脱敏值。

## 后续步骤

- [架构设计](architecture_zh.md)：请求处理、协议转换、任务与证据。
- [同类研究](landscape_zh.md)：相关系统、论文与标准。
- [测试评估](../../README_zh.md)：验收结果与指标。
