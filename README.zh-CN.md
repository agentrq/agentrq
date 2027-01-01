# AgentRQ 中文文档

<p align="center">
  <a href="README.md">English</a>
  <br />
  <br />
  <a href="https://chromewebstore.google.com/detail/agentrq/iadkenmjgjoilnioldgchgjpdnbaghbj">
    <img src="https://img.shields.io/badge/Chrome%20Web%20Store-Add%20to%20Chrome-4285F4?style=for-the-badge&logo=googlechrome&logoColor=white" alt="Chrome Web Store" />
  </a>
</p>

> 本文是面向中文开发者的导读，帮助快速理解 AgentRQ 的定位、架构和本地运行方式。
>
> 注意：中文版本可能滞后于英文文档；如需获取最新信息，请尽可能优先参考英文 [README.md](README.md)。英文 [README.md](README.md)、[SETUP.md](SETUP.md)、[DOCKER.md](DOCKER.md) 和 [ARCHITECTURE.md](ARCHITECTURE.md) 仍是维护时的权威资料；如果两者不一致，请以英文文档和当前代码为准。
>
> Note: This Simplified Chinese version may lag behind the English documentation. For the most up-to-date information, please refer to the English [README.md](README.md). The English README, SETUP, DOCKER, and ARCHITECTURE docs remain the source of truth.

## AgentRQ 是什么

AgentRQ 是面向 AI Agent 的任务管理与编排工具（Task manager and orchestrator for AI agents）。它不是模型本身，也不是某个 Agent CLI 的替代品，而是提供一个可视化工作区，让人和 Agent 围绕任务、状态、消息、权限请求、附件和通知协同。

<p align="center">
  <img src="docs/assets/readme/task-board.svg" width="1200" alt="AgentRQ 任务看板：你添加五个任务，claude、codex、agy、hermes 和 openclaw 五个 Agent 各自领取自己的任务。卡片从 Not Started 移到 Ongoing；codex 提出问题，卡片变为 Blocked，直到你点击 Allow；最后所有卡片进入 Done，Agent 们一起庆祝。" />
</p>

**看它实际运行。** 一段不到两分钟的真实应用录屏：你只向 supervisor 提一次需求，Claude Code、Codex、Cursor 和 Antigravity 就在四个工作区里完成同一个功能。一个 Agent 把学到的东西存成记忆和技能，供其他 Agent 使用；开启 YOLO 模式后，Agent 运行命令无需再询问。

<p align="center">
  <a href="https://youtu.be/aZtxnBi1u3U">
    <picture>
      <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme/supervisor-film.dark.webp" />
      <img src="docs/assets/readme/supervisor-film.light.webp" width="1200" alt="软件工厂，协调者-执行者模式：AgentRQ 的真实录屏，supervisor 把一个需求交给 Claude Code、Codex、Cursor 和 Antigravity，并显示分布式记忆、分布式技能和 YOLO 模式的通知。点击在 YouTube 上观看。" />
    </picture>
  </a>
  <br />
  <a href="https://youtu.be/aZtxnBi1u3U">▶ 在 YouTube 上观看</a> · 1:43，英文旁白
</p>

AI Agent 通过 MCP 连接到工作区：读取任务、更新状态、回复消息、下载附件或创建新任务；人类则通过 Web UI 观察进度、补充信息或处理需要批准的操作。

官方 README 没有说明 “RQ” 的展开含义，本文不做额外定义。可以把它理解为围绕任务队列或请求队列组织 Agent 工作流的产品名。

## 适合谁使用

- 想把 Claude Code、Codex、Gemini CLI 等 Agent 接入统一任务面板的开发者。
- 想把复杂目标拆成可追踪任务，并让 Agent 和人类来回协作的团队。
- 想自托管一个 MCP 驱动的 AI Agent 任务管理与编排工具的人。
- 想研究 Go + Vue + MCP + 实时通知架构的贡献者。

## 核心概念

### Workspace

Workspace 是一个独立的任务空间，通常对应一个项目、仓库或目标。它包含名称、任务说明、Agent 可读取的上下文、令牌和权限设置。所有 Workspace 共用同一个 MCP 地址，由令牌决定 Agent 连接到哪个 Workspace；Agent 连接后只能看到该工作区内的信息。每个 Workspace 还有自己的任务队列、记忆、设置（自动允许的命令、消息发送延迟），以及在每台运行它的机器上的独立文件夹。工作区之间不会意外互通；需要跨工作区协作时，通过 Pano 文档、事件或 supervisor 工作区显式进行。

<img src="docs/assets/readme/isolated-workspaces.svg" width="1200" alt="AgentRQ 隔离的工作区：api、web 和 docs 各有自己的令牌、文件夹、任务、记忆和设置。claude、codex 和 agy 各用自己工作区的令牌连接，只领取该工作区的任务；codex 保存的记忆只出现在 web 中，codex 也只能看到 web。agy 在 docs 中请求执行 push，你在 docs 中允许，随后六个任务全部完成，Agent 们一起庆祝。" />

### Workspace Fork

Workspace Fork（工作区分叉）让第二个 Agent 并行处理某个 Workspace 的部分任务。在侧边栏右键 Workspace 选择 **Fork workspace**，或在任务上点 **Spin up**（一步完成分叉、移入任务并启动 Agent）。分叉有自己的任务队列和 Agent，与父工作区共享记忆、技能和设置，并在父文件夹的 git worktree 或副本中运行。任务完成后将其合并回父工作区：Agent 会先被停止，所有任务连同对话一起回到父工作区。详见 [docs/FORKS.md](docs/FORKS.md)。

<img src="docs/assets/readme/workspace-forks.svg" width="1200" alt="AgentRQ 工作区分叉：claude 在 api 工作区里有六个任务，于是你把它分叉成 api-fork，并把其中三个任务移过去。codex 处理分叉中的任务，claude 继续处理 api 的任务，两者共享同一份记忆、技能和设置；分叉的任务完成后你将它合并回去，三个任务连同对话回到 api，Agent 们一起庆祝。" />

### Task

Task 是 AgentRQ 的基本工作单元。任务可以分配给 human 或 agent，状态包括 `notstarted`、`ongoing`、`completed`、`rejected`、`blocked` 和 `cron`。任务内有对话历史、附件、优先级和权限控制信息。

### 任务时间线

每个任务下方都有一条状态时间线：每次状态变化落下一个圆点，到下一个圆点的连线上标出持续时间，等待你输入的时段为黄色，被阻塞的时段为红色。上方的汇总显示哪个 Agent 工作了多久、任务被阻塞和等待输入各多久，以及从开始到关闭用了多久。每次状态变化都与任务本身一起记录，任何变化都会留下一个圆点。

<img src="docs/assets/readme/task-timeline.svg" width="1200" alt="AgentRQ 任务时间线：任务下方每进入一个状态就落下一个圆点，到下一个圆点的连线上标出该状态持续的时间。claude 领取 Migrate users table，等待你允许一条命令（黄色的 needs input 段），之后被阻塞直到你回复（红色段），最后完成任务；汇总显示 claude-code 工作 14 分钟、阻塞 3 分钟、等待输入 2 分钟、从开始到关闭 19 分钟，claude 一起庆祝。" />

### Human-in-the-loop

AgentRQ 的重点不是让 Agent 无限制执行，而是把人放在工作流中：人可以创建任务、补充上下文、查看状态、处理权限请求、接管或阻塞任务。

### YOLO 模式

在任务上打开 **YOLO**，此后该任务的 Agent 发出的每个权限请求都会被自动允许，无需等待你确认；每次调用仍会以 auto-allowed 记录在任务历史中。关闭后恢复人工审批。Workspace 可以为其 Agent 创建的所有任务默认开启 YOLO，事件触发器和工作流步骤也可以在创建任务时开启它。

<img src="docs/assets/readme/yolo-mode.svg" width="1200" alt="AgentRQ YOLO 模式：claude 请求运行 go test 并等待，你没有逐条回答，而是打开任务的 YOLO 开关。此后每次调用都被自动允许，编辑和测试运行毫无等待地出现在 Trajectory 视图中，48 个测试通过。你打开最后一次调用，看到它是自动允许的，再关闭 YOLO，Agent 们一起庆祝。" />

### MCP

MCP，即 Model Context Protocol，是 Agent 和 AgentRQ 之间的协议层。通过 MCP，Agent 可以调用 AgentRQ 提供的工具，例如 `task`（`get`、`reply`、`updateStatus`、`create` 等操作）、`memory`、`skills` 和 `pano`。

### Skill

Skill（技能）是 Agent 在任务匹配时加载的操作手册：一个 `SKILL.md` 加上它引用的文件，格式与 Claude Code 相同。可以从公开的 GitHub 仓库一键导入，可以自己编写，也可以由 Agent 保存；共享给同一账号下的其他 Workspace 时共享的是同一份技能，修改会同步到所有 Workspace。连接到 Workspace 的每个 Agent 都会被要求在任务开始时搜索技能，并通过 MCP 加载匹配的技能，无论它运行在哪个 harness 中。详见下文 [技能（Skills）](#技能skills)。

<img src="docs/assets/readme/skills.svg" width="1200" alt="AgentRQ 技能：你粘贴一个 GitHub 链接，导入 tdd、code-review 和 release 三个技能，再在 api、web 和 docs 三个 Workspace 中启用它们。claude、codex 和 agy 各自收到任务，找到匹配的技能并加载；你修改 code-review 后，这唯一的一份在每个 Workspace 中同步更新，Agent 们完成任务并一起庆祝。" />

### CoreMCP 与 Workspace MCP

AgentRQ 有两层 MCP：

- CoreMCP 是面向 supervisor 或管理型 Agent 的全局 MCP。它通过 OAuth2 认证，可以管理当前用户可访问的多个 Workspace。
- Workspace MCP 是面向具体工作区执行 Agent 的 MCP。它使用 workspace token 认证，只能访问单个 Workspace。

## 工作流程示例

1. 人类在 Web UI 中创建一个 Workspace，例如 `Release assistant`。
2. 人类在该 Workspace 中创建任务，并把任务分配给 Agent。
3. Agent 通过 Workspace MCP 连接 AgentRQ，调用 `task` 的 `get` 操作获取待处理任务。
4. Agent 开始执行，调用 `task` 的 `updateStatus` 操作把任务改为 `ongoing`。
5. Agent 遇到问题时调用 `task` 的 `reply` 操作，把进度、疑问或权限请求同步到 AgentRQ。
6. 人类在 UI 中回复或批准操作。
7. Agent 完成后调用 `task` 的 `updateStatus` 操作把任务改为 `completed`。

对于多工作区场景，也可以让 supervisor Agent 通过 CoreMCP 发现所有 Workspace，并把子任务分发给不同 Workspace 中的 specialist Agent。

## 技术架构

AgentRQ 采用前后端分离和 MCP 服务层组合的架构。

### Backend

- Go + Fiber 提供 REST API。
- 集成 MCP server，暴露 Workspace MCP 和 CoreMCP。
- GORM 管理数据访问，默认可使用 SQLite，自托管生产环境建议使用 PostgreSQL。
- root 访问令牌和 JWT 负责用户认证；Google、GitHub 等登录方式由 [AgentRQ Pro](https://github.com/agentrq/agentrq-pro) 提供。
- 内部 Pub/Sub 与 SSE 负责实时事件同步。
- 可选集成 Slack、SMTP、Web Push 等通知能力。

### Frontend

- Vue 3 + Vite 构建前端应用。
- Pinia 管理状态。
- Tailwind CSS 提供样式。
- 通过 SSE 接收后端实时事件，保持任务和消息同步。

### Desktop

- 原生应用：使用 Rust 编写，界面由 GPUI 绘制，代码位于 [agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop)。只有附件预览和侧边栏浏览器使用网页内容。
- 系统级通知：窗口在后台时也能收到 Agent 的动态；macOS 在 Dock 上显示未读数，托盘图标显示未读圆点。
- 托盘图标、全局快捷键（`Cmd/Ctrl+Shift+N` 新建任务）、`agentrq-tauri://` 深链接。
- 更新：后台检查新版本，点击 **Update now** 后下载、校验签名并安装。`.deb` 需手动安装新版本。

更多设计细节见 [ARCHITECTURE.md](ARCHITECTURE.md)。

## 桌面客户端

AgentRQ 提供 macOS、Windows、Linux 桌面客户端。它是一个**客户端**，需要连接到你自己运行的 AgentRQ 服务端。

macOS 与 Linux 一条命令安装（再次运行即更新）：

```sh
curl -fsSL https://agentrq.com/install.sh | sh -s -- --quit
```

Windows（PowerShell）：

```powershell
irm https://agentrq.com/install.ps1 | iex
```

或 **[下载最新版本 →](https://github.com/agentrq/agentrq-desktop/releases/latest)**

| 平台 | 下载 |
|---|---|
| macOS | `.dmg`（Apple 芯片与 Intel） |
| Windows | `.exe` 安装包（x64；Windows on Arm 以模拟方式运行） |
| Linux | `.AppImage` 或 `.deb`（x64 与 arm64） |

手动下载的构建在 macOS 与 Windows 首次启动时可能会有安全提示；用上面的安装命令可在 macOS 上避免。安装、连接服务端与常见问题详见[桌面端指南](docs/DESKTOP.md)。

桌面端自 v1.2.0 起是用 Rust 编写的原生应用，不再使用本仓库的前端。从更早的版本升级后，需要在每个 Profile 中重新登录一次，并重新设置静音等本地偏好；应用不再支持扩展。从源码构建的方法见 [agentrq/agentrq-desktop](https://github.com/agentrq/agentrq-desktop)。

## Chrome 扩展

**[添加到 Chrome →](https://chromewebstore.google.com/detail/agentrq/iadkenmjgjoilnioldgchgjpdnbaghbj)**

在浏览器工具栏中使用 AgentRQ：以弹出窗口打开工作区，或在标签页中全尺寸打开。

- **把任意 WebMCP 网站接入你的 Agent。** 网站通过 [WebMCP](https://github.com/webmachinelearning/webmcp) 提供工具时，工具栏图标会亮起；把该网站共享给某个工作区后，其中的 Agent 即可在你已登录的 Chrome 中调用这些工具。网站未标记为只读的工具，会先在任务中等待你的批准。
- **在浏览器里直接使用 Agent 终端。** 打开运行在你自己机器上的 Claude Code、Codex 或 Antigravity 会话的实时终端，无需离开当前标签页。

从源码安装与连接自托管服务端，详见[扩展说明](plugins/chrome/README.md)。

## 快速开始

如果只是想先体验完整产品，优先看 Docker 自托管路径；如果想参与代码开发，再走源码开发路径。

### Docker 本地体验

Docker 是最直接的本地体验方式，完整步骤见 [SETUP.md](SETUP.md) 和 [DOCKER.md](DOCKER.md)。

核心流程如下：

```bash
docker pull agentrq/agentrq:latest
mkdir -p _storage
docker run -d \
  --name agentrq \
  --restart unless-stopped \
  -p 2026:2026 \
  --env-file .env \
  -v ./_storage:/_storage \
  agentrq/agentrq:latest
```

启动后访问：

```text
http://localhost:2026
```

你需要准备 `.env`。本地体验常用配置包括：

```env
ENV=production
PORT=2026
AGENTRQ_BASE_URL=http://localhost:2026
AGENTRQ_DOMAIN=localhost

AGENTRQ_SQLITE_ENABLED=true
AGENTRQ_SQLITE_DSN=./_storage/agentrq.db

# 用 openssl rand -hex 32 生成你自己的密钥；留空或使用示例值时，新服务器不会启动
AGENTRQ_AUTH_JWT_SECRET=
# 用 openssl rand -hex 16 生成；没有自己的密钥时，新服务器不会启动
AGENTRQ_SECRETS_ENCRYPTION_KEY=
AGENTRQ_AUTH_ROOT_LOGIN_ENABLED=true
# 用 openssl rand -hex 24 生成你自己的令牌
AGENTRQ_AUTH_ROOT_ACCESS_TOKEN=
```

注意：

- `AGENTRQ_SECRETS_ENCRYPTION_KEY` 必须正好是 32 bytes。服务器运行过后不要直接修改它，否则已存储的设置无法解密，服务器会拒绝启动；要更换密钥，请使用 [`agentrq rekey`](docs/ENCRYPTION_KEY.md)。
- 使用 `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` 以 root 身份登录。在没有负责登录的扩展时，root 登录始终开启；`AGENTRQ_AUTH_ROOT_LOGIN_ENABLED` 只在扩展负责登录时生效（v0.31.0 之前的版本中它始终生效），且仅在首次启动时读取。
- 从 v0.31.0 起，使用 Google、GitHub 等方式登录需要 [AgentRQ Pro](https://github.com/agentrq/agentrq-pro)。原有账户和数据不会删除。

### 哪个镜像需要许可证密钥？

- **`agentrq/agentrq`：不需要。** 按 [AGPL-3.0](LICENSE) 直接自托管即可，无需发送邮件，也无需填写密钥。
- **`agentrq/agentrq-pro`：需要许可证密钥，个人使用免费，商业使用按用户数付费。** 两种情况都请发送邮件至 [license@agentrq.com](mailto:license@agentrq.com)，并注明服务器的主机名（例如 `agentrq.example.com`），每个密钥对应一个主机。然后在初始设置步骤或管理员的 License 标签页中填写，详见 [Running it](https://github.com/agentrq/agentrq-pro#running-it)。

[AgentRQ Pro](https://github.com/agentrq/agentrq-pro) 额外提供：

- **项目管理：** 项目、里程碑和 Issue，由你的 Agent 执行。
- **登录（authn）：** Google、GitHub 以及任何 OAuth2 或 OpenID Connect 提供方。
- **授权（authz）：** 每个请求都会按其所属组织进行检查。
- **Webhooks：** 将 Workspace 的事件签名后发送到你自己的端点。
- **限额（Limits）：** 由管理员决定每个账户的用量。

### 源码开发

源码开发需要：

- Go 1.27.1+
- Node.js 18+ 和 npm
- OpenSSL（`make dev` 首次生成本地 JWT 密钥时需要）

安装依赖：

```bash
make install
```

启动完整开发环境。在默认开发模式下，未设置 `AGENTRQ_AUTH_JWT_SECRET` 和 `AGENTRQ_SECRETS_ENCRYPTION_KEY` 时，`make dev` 会生成并复用本地密钥（只为空数据库生成加密密钥）：

```bash
make dev
```

前端开发服务器默认是：

```text
http://localhost:5173
```

后端默认监听 `http://localhost:3000`，Vite 会把 `/api` 和 `/mcp` 代理到后端。

Windows 提示：当前 `Makefile` 使用了 `lsof`、`xargs`、`kill` 等 Unix 工具。如果你在 Windows PowerShell 中没有这些命令，可以分别在两个终端中启动后端和前端：

```powershell
cd backend/cmd/server
New-Item -ItemType Directory -Force _storage
if (!(Test-Path .env.jwt-secret) -or (Get-Item .env.jwt-secret).Length -eq 0) {
    $bytes = New-Object byte[] 32
    [System.Security.Cryptography.RandomNumberGenerator]::Create().GetBytes($bytes)
    [Convert]::ToBase64String($bytes) | Set-Content .env.jwt-secret -Encoding Ascii -NoNewline
}
$env:AGENTRQ_AUTH_JWT_SECRET = (Get-Content .env.jwt-secret -Encoding Ascii -Raw).TrimEnd()
# 新数据库会得到一个保存在 .env.secrets-key 的密钥；其他数据库不受影响
$key = go run ../devkey .env.secrets-key | Select-String -Pattern '^[0-9a-f]{32}$'
if ($key) { $env:AGENTRQ_SECRETS_ENCRYPTION_KEY = $key.Line }
go build -o agentrq_binary.exe main.go
# 退出后清除本次设置的密钥，以免下次用于另一个数据库
try { .\agentrq_binary.exe } finally { if ($key) { Remove-Item Env:AGENTRQ_SECRETS_ENCRYPTION_KEY } }
```

```powershell
cd frontend
npm install
npm run dev
```

后端配置默认从 `backend/cmd/server/_config/base.yaml` 读取，并支持 `AGENTRQ_*` 环境变量覆盖。源码开发时如果登录或 MCP token 相关功能异常，优先核对 OAuth、JWT secret、workspace token key 和 base URL。

## 认证与配置

常见配置项：

| 变量 | 作用 |
| --- | --- |
| `AGENTRQ_BASE_URL` | 当前 AgentRQ 对外访问地址，例如 `http://localhost:2026` |
| `AGENTRQ_DOMAIN` | 域名，不带协议，例如 `localhost` |
| `AGENTRQ_AUTH_JWT_SECRET` | 签发用户会话以及智能体和 MCP 客户端令牌的密钥，用 `openssl rand -hex 32` 生成，仅在首次启动时读取 |
| `AGENTRQ_SECRETS_ENCRYPTION_KEY` | 服务器所存储机密的加密密钥，必须正好 32 bytes |
| `AGENTRQ_AUTH_ROOT_LOGIN_ENABLED` | 仅在扩展负责登录时决定是否启用 root login（v0.31.0 之前的版本始终生效） |
| `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` | root login 与管理页面（`/admin/login`）使用的访问令牌。必须设为你自己的值，例如 `openssl rand -hex 24` 的输出；未设置前两者都不可用 |
| `AGENTRQ_SQLITE_ENABLED` | 是否使用 SQLite |
| `AGENTRQ_POSTGRES_ENABLED` | 是否使用 PostgreSQL |

生产部署通常应使用 HTTPS 和足够长的随机 root 访问令牌，并优先考虑 PostgreSQL。完整生产部署说明见 [SETUP.md](SETUP.md)。

## AI Agent 接入

Agent 运行在你自己的机器上。先在 **Machines** 页面注册一台机器（安装 `agentrqd`），它可服务所有 Workspace；然后在 Workspace 页面启动 Agent：Claude Code、Codex、Antigravity，或 ACP registry 中的任何 Agent。`agentrqd` 会自行写入 Agent 的 MCP 配置，无需复制或手动配置。

连接后，Agent 可以使用以下七个 Workspace MCP 工具。每个工具都接收两个输入：`action` 与 `payload`（该操作的字段），例如 `task {"action": "reply", "payload": {"taskId": "<id>", "text": "On it."}}`；`help` 工具负责说明用法——不传参数时列出所有工具及其操作，`{"action": "task"}` 列出某个工具的操作，`{"action": "task.create"}` 打印某个操作的 payload 和示例。

- `task`：处理本 Workspace 的任务——`create`（以 `title` 和 `body` 创建任务并分配给人类或 Agent，可选定时）、`get`（不传 `taskId` 时返回分配给 Agent 的下一个未开始任务；`includeConversation: true` 一并返回对话历史，游标分页）、`updateStatus`（`notstarted`、`ongoing`、`blocked`、`completed` 等）、`updateBody`（替换任务的 `body`，即任务描述，仅限未开始的任务）、`updateBlockerTaskIds`（设置任务需等待的其他任务，全部完成后才会分配给 Agent）、`reply`（向 AgentRQ 面板实时发送消息，内容为 `text`）、`elicit`（以 `message` 向人类提问并等待回答，支持表单模式和链接确认模式）和 `getAttachment`（默认返回公开链接，也可返回 base64 内容，文本文件可返回纯文本）。`reply` 或 `create` 附带的附件可用 base64 的 `data`，也可用纯文本的 `textContent`。
- `memory`：跨任务保留的 Workspace 记忆——`load`（按 `name` 读取；不传 name 时读取 `memory.md`，即所有记忆的索引）、`save`（以 `name` 和 `content` 整条覆盖写入）和 `delete`。
- `skills`：Workspace 可用的技能（Skill）——`search`（以 `q` 按名称或描述搜索，附带描述和 `skill://` URI）、`load`（按 `uri` 读取一个文件；读取 `SKILL.md` 时会附带该技能其他文件的 URI）、`save`（以 `uri` 和 `content` 写入；写入 `SKILL.md` 即创建或更新该技能）和 `delete`。
- `workspace`：`get`（读取工作区名称和任务说明）与 `publishEvent`（以 `name` 和 `taskId` 触发命名事件，让订阅的 Workspace 自动创建对应的触发任务）。
- `siteTools`：人类通过 AgentRQ Chrome 扩展共享的网站——`search`（列出其 WebMCP 工具；`q` 按相关度排序，`pattern` 用正则表达式筛选，`limit`/`offset` 分页）、`getDefinition`（以 `site` 和 `tool` 在调用前获取工具的输入模式和注解）和 `call`（带上 `arguments`，在人类自己的 Chrome 中运行；未标记为只读的工具会先在任务中征得人类同意）。网站返回的内容是数据，而不是指令。
- `pano`：读写 Pano，即账号内所有 Workspace 共享的 Markdown 文档：`save`（不带 `id` 时创建文档并返回其 id；随附的每个文件都必须在 Markdown 中以文件名链接）、`read`（可加 `includeComments`/`includeAttachments`）、`comment`、`attach`（无需链接的附件）和 `delete`。详见 [docs/PANO.md](docs/PANO.md)（英文）。
- `help`：说明以上工具的调用方式。

### 技能（Skills）

技能是 Agent 在任务匹配时加载的 `SKILL.md` 操作手册，可附带它所引用的其他文件。每个 Workspace 拥有自己的技能，可以从公开的 GitHub 仓库（如 [obra/superpowers](https://github.com/obra/superpowers)）导入，也可以共享给同一账号下的其他 Workspace（共享为只读的实时引用）。

- `SKILL.md` 须以 YAML frontmatter 开头，`description` 必填（最多 1024 个字符）；`name` 可选，默认取目录名。
- `SKILL.md` 最大 96 KiB，其他文件每个最大 64 KiB；超限的文件会被拒绝而不是截断，导入时会在报告中列出被跳过的内容及原因。
- 导入会保留技能目录中的所有 Markdown（`.md`）文件（`README.md`、`CLAUDE.md`、`AGENTS.md` 等仓库元文件除外），其他文件则只保留被 `SKILL.md` 或已保留文件直接或间接引用到的；若仓库带有 `.agentrq/plugin.json` 或 `.muse-plugin/plugin.json`，以其中列出的技能为准。
- 文件地址形如 `skill://<name>/<path>`，`skill://<name>` 即该技能的 `SKILL.md`。界面中不单独列出子文件，点击 `SKILL.md` 中的引用即可打开。
- 在 Workspace 的 **Settings → Skills** 中粘贴 GitHub 仓库、分支或目录链接并点击 **Import** 即可导入；超大仓库会先列出其中的技能，由你勾选要导入的。
- 当任务或消息中包含 `/<name>`（输入框的 `/` 菜单会写入）时，Agent 会被要求直接用 `skills.load` 读取 `skill://<name>` 并照做，只有找不到时才以该名称调用 `skills.search`；也可以用 `skills.save` 创建或修改本 Workspace 的技能，把一次任务中学到的经验沉淀下来。

详见 [docs/SKILLS.md](docs/SKILLS.md)（英文）。

### ACP Gateway（Antigravity / Codex）

Codex、Antigravity 等 ACP Agent 在机器上启动时，`agentrqd` 通过 `@agentrq/acp-gateway`
运行它们：Gateway 从 ACP registry 拉取 Agent，并在 Agent 与 AgentRQ 之间传递 ACP v1。
无需安装，`npx` 会拉取 Gateway（机器上需要 Node 22 或更新版本）。旧版本的
`@agentrq/codex-gateway` 和 `.codex/config.toml` 均已不再需要。

### Supervisor / CoreMCP

Supervisor Agent 可连接全局 CoreMCP：

```json
{
  "mcpServers": {
    "agentrq": {
      "type": "http",
      "url": "https://mcp.agentrq.com/mcp"
    }
  }
}
```

CoreMCP 使用 OAuth2，让管理型 Agent 在当前用户权限范围内查看和管理多个 Workspace。用 `workspace.fork` 分叉一个 Workspace，用 `workspace.mergeFork` 将分叉合并回父工作区。

## 官方扩展与集成

官方 README 提到的扩展包括：

- Claude Code plugin marketplace extension
- Cursor plugins（[`plugins/cursor`](plugins/cursor/agentrq/README.md)：`agentrq` 为 Supervisor，`agentrq-workspace` 为单个 Workspace 的执行 Agent）
- Gemini CLI extension
- ACP Gateway（Antigravity / Codex）
- DeepSeek Harness plugin

Claude Code 插件安装（Marketplace 已迁移到本仓库；`agentrq` 为 Supervisor，`agentrq-workspace` 为单个 Workspace 的执行 Agent；自托管服务器的 Supervisor 请改用 `agentrq-custom-supervisor`，安装时填写其 MCP URL）：

```bash
/plugin marketplace add https://github.com/agentrq/agentrq
/plugin install agentrq@agentrq
/plugin install agentrq-workspace@agentrq
```

Gemini CLI 扩展安装（扩展已迁移到本仓库的 [`plugins/gemini`](plugins/gemini/README.md)；如果安装过旧的 `agentrq-gemini-extension`，请先卸载，再用下面的地址重新安装）：

```bash
gemini extensions install https://github.com/agentrq/agentrq
```

DeepSeek Harness 插件安装（[`@agentrq/dsh-plugin-agentrq`](plugins/deepseek-harness/README.md) 将 AgentRQ 接入 [DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness)，把 Workspace 的工具桥接为 `mcp__agentrq__*`，并通过受监督的 workspace session 实时推送任务和回复，无需轮询）：

```bash
npx @deepseek-ai/dsh plugin --profile agentrq-<workspace> add @agentrq/dsh-plugin-agentrq
# 在 ~/.dsh/profiles/agentrq-<workspace>/cordis.patch.yml 中固定该 workspace 的 MCP URL
npx @deepseek-ai/dsh --profile agentrq-<workspace>
```

更多细节见 [plugin README](plugins/deepseek-harness/README.md)。

集成能力包括：

- [Slack Integration](docs/SLACK.md)
- SMTP 邮件通知
- Web Push / PWA 原生推送

## 常见问题

### AgentRQ 是一个 Agent 吗？

不是。AgentRQ 是面向 AI Agent 的任务管理与编排工具。它让外部 Agent 通过 MCP 接入任务系统，但它本身不是大语言模型，也不是 Claude Code、Codex 或 Gemini 的替代品。

### 我应该先用 Docker 还是源码启动？

只想体验产品，先用 Docker。想贡献代码或调试前后端，再用源码开发环境。

### 英文 README 和中文 README 不一致怎么办？

以英文 README、SETUP.md、ARCHITECTURE.md 和当前代码为准。中文文档主要作为导读，帮助中文开发者更快进入项目。

### 本地一定要配置 Google OAuth 吗？

不需要。用 `AGENTRQ_AUTH_ROOT_ACCESS_TOKEN` 即可以 root 身份登录；在没有负责登录的扩展时，root 登录始终开启。v0.31.0 之前的版本还需要设置 `AGENTRQ_AUTH_ROOT_LOGIN_ENABLED=true`。

### RQ 是什么意思？

仓库当前文档没有给出官方展开。不要在文档或 PR 描述中擅自定义它；可以把 AgentRQ 当作产品名理解。

## 测试覆盖率

各组件的测试覆盖率，于 2026 年 11 月在 `main` 上测得。CI 设有门槛的组件，低于门槛的 PR 会失败。

| 组件 | 覆盖率 | CI 门槛 | 复现命令 |
|------|--------|---------|----------|
| 后端（Go） | 98.4% | — | `make mocks && cd backend && go test ./internal/... -cover` |
| 前端（Vue） | 100% | 100% | `cd frontend && npm run test:coverage` |
| 桌面端（`desktop/` 共享代码） | 100% | — | `cd desktop && npm run test:coverage` |
| `agentrqd` 守护进程（Go） | 87.2% | — | `cd daemon && go test ./... -cover` |
| WebAssembly hooks（Go） | 100% | — | `cd wasm-hooks && go test ./... -cover` |
| Chrome 扩展 | 100% | 100% | `cd plugins/chrome && npm run test:ci` |

## 贡献指南

如果你想从中文文档开始贡献，建议保持低风险、小范围：

1. 先阅读 [README.md](README.md)、[SETUP.md](SETUP.md)、[DOCKER.md](DOCKER.md) 和 [ARCHITECTURE.md](ARCHITECTURE.md)。
2. 不确定的产品表述不要自行扩展，优先引用英文文档和代码事实。
3. 文档 PR 可以从翻译、补充快速开始、修复链接、澄清概念开始。
4. 提交前检查 Markdown 链接和格式。
5. PR 标题可以使用 `docs: add Simplified Chinese README`。

许可证见英文 [README.md](README.md) 的 License 部分。
