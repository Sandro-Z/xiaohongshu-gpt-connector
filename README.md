# Xiaohongshu GPT Connector

支持远程 MCP 和 OAuth 的 AI 服务可以通过 `https://你的域名/mcp` 接入。公网模式使用独立的 Compose 配置，每个 AI 服务单独注册，连接时由账号持有人登录授权。启动命令、回调地址和客户端配置见[公网 OAuth 部署指南](deployment/public/README.md)。

一个可部署在自己服务器上的面向研究和信息检索的非官方小红书连接器：在本机 Docker 中运行只读
Xiaohongshu MCP、有头 Chrome 和 noVNC，并通过 OpenAI Secure MCP Tunnel 将 MCP
连接到 ChatGPT 网页端或客户端。避免在工作电脑上Agent自动化占用图形界面的麻烦，同时支持网页端ChatGPT。


> [!WARNING]
> 本项目与小红书、OpenAI 均无隶属或官方合作关系。使用者应自行遵守适用法律、账号
> 安全要求、网站服务条款和访问频率限制。不要将其用于批量采集、绕过访问控制或账号
> 互动自动化。

## 架构

```text
ChatGPT Web / Desktop
          │
          │ OpenAI Secure MCP Tunnel（仅出站 HTTPS）
          ▼
OpenAI tunnel-client ── Docker 内网 ── Xiaohongshu MCP :18060
                                              │
                                              ▼
                                      有头 Chrome / DISPLAY :99
                                              │
                              Xvfb + Fluxbox + x11vnc + noVNC
                                              │
                                      127.0.0.1:6080
```

代码和持久化数据分离：

- 代码：`~/xiaohongshu-gpt-connector`
- 数据：`/data/xiaohongshu-gpt-connector`
- MCP、noVNC 和 Tunnel 管理端口均只绑定 `127.0.0.1`

## 功能

- Streamable HTTP MCP：`http://127.0.0.1:18060/mcp`
- 独立有头浏览器，不占用用户桌面浏览器
- noVNC 浏览器观察界面：`http://127.0.0.1:6080/vnc.html`
- Cookie、日志、图片和秘密全部持久化到 `/data`
- OpenAI 官方 Secure MCP Tunnel Docker profile
- 登录失效时向模型返回稳定的 `AUTHENTICATION_REQUIRED` 错误
- 研究模式只暴露 6 个工具：
  - `check_login_status`
  - `get_login_qrcode`
  - `list_feeds`
  - `search_feeds`
  - `get_feed_detail`
  - `user_profile`
- 不暴露发布、评论、点赞、收藏或删除账号数据等写操作

## 开源来源与原创边界

### 直接复用的主要开源项目

| 组件 | 固定版本 | 本项目中的作用 | 是否修改 | 许可证 |
| --- | --- | --- | --- | --- |
| [xpzouying/xiaohongshu-mcp](https://github.com/xpzouying/xiaohongshu-mcp) | `6fb866a7db4e3dcce8dc00a0dde07370f3b12946` | 小红书登录、搜索、笔记读取、浏览器自动化和 MCP 基础服务 | 是 | Apache-2.0 |
| [openai/tunnel-client](https://github.com/openai/tunnel-client) | `v0.0.12` / `881c9a8fed7cccbe6607cd419863bbca506b8215` | 将本机私有 MCP 通过出站连接接入 OpenAI | 否；使用官方镜像并固定 digest | Apache-2.0 |
| [noVNC](https://github.com/novnc/noVNC)、[x11vnc](https://github.com/LibVNC/x11vnc)、Xvfb、Fluxbox、websockify、Supervisor | 由运行时镜像的软件包仓库解析 | 提供隔离的 X11 桌面和浏览器观察界面 | 仅编排配置 | 各项目各自许可证 |
| Docker / Docker Compose | 主机安装版本 | 构建、网络、卷、健康检查和生命周期管理 | 仅 Compose 配置 | 各项目各自许可证 |

Go 间接依赖由上游项目的 `go.mod` / `go.sum` 管理，不应被视为本项目原创代码。

### 本项目新增的组件

1. **只读研究工具面**
   - 新增 `research_tools.go`，用 `XHS_RESEARCH_ONLY` 切换到 6 个只读/登录工具。
   - 修改上游 `mcp_server.go`，在研究模式下不注册写操作。
   - 为每个内容读取工具增加登录前置检查。

2. **模型可执行的认证告警**
   - 登录失效返回 `AUTHENTICATION_REQUIRED`。
   - 登录检查自身失败返回 `AUTHENTICATION_CHECK_FAILED`。
   - 告警包含获取二维码和复查登录状态的后续动作。
   - 新增对应的 Go 单元测试。

3. **独立有头浏览器环境**
   - 使用 Xvfb、Fluxbox、x11vnc 和 noVNC 提供隔离显示器，便于用户进行扫码/账号密码登录。
   - 自动生成权限为 `0600` 的随机 VNC 密码。
   - Chrome 按 MCP 请求启动；空闲时 noVNC 只有黑色根窗口是正常现象。

4. **Docker 和安全边界**
   - 多阶段 Go 构建，构建阶段执行 `go test ./...`。
   - 容器使用 UID/GID `1000:1000` 和 `no-new-privileges`。
   - 所有宿主机端口只监听回环地址。
   - 镜像使用不可变 digest 固定。

5. **OpenAI Secure Tunnel 编排**
   - 使用官方 `ghcr.io/openai/tunnel-client` 镜像。
   - Tunnel ID 与运行时 API key 只存放在 `/data`，不进入代码、镜像或命令行。
   - 提供交互式凭据配置、健康检查和状态脚本。

6. **AI 工作流**
   - 新建 Codex 本地插件/Skill，用于网页搜索时同步检索小红书。
   - 新建独立 ChatGPT Skill，明确要求在检索小红书/要求检索网上信息的时候都可触发（全网搜索/各种可能的渠道搜索），在触发后先调用已单独连接的 `XHS-mcp`，再进行网页与小红书双路取证；XHS 不可用时明确降级为仅网页证据。
   - 网页版 Skill 源码维护在 `skills/xhs-web-research-web.zip/`.

## 目录

```text
.
├── docker-compose.yml
├── deployment/
│   ├── Dockerfile.xiaohongshu
│   ├── start-x11vnc.sh
│   └── supervisord.conf
├── scripts/
│   ├── build-chatgpt-skill.sh
│   ├── configure-tunnel.sh
│   ├── validate-chatgpt-skill.sh
│   └── status.sh
├── skills/
│   └── xhs-web-research/
│       ├── SKILL.md
│       └── agents/openai.yaml
├── upstream/
│   ├── xiaohongshu-mcp/
│   └── tunnel-client/
└── OPERATIONS.md
```

`upstream/` 保留了上游许可证、NOTICE 和版本信息。公开分发或制作 release 时必须继续
保留这些文件，并在修改过的上游文件中保留清晰的变更说明。

## 快速开始

### 前置条件

- Linux x86_64
- Docker Engine 与 Docker Compose v2
- 能创建 `/data/xiaohongshu-gpt-connector`
- 当前 Compose 默认容器用户为 UID/GID `1000:1000`

### 1. 创建数据目录

```bash
sudo install -d -o 1000 -g 1000 -m 0750 \
  /data/xiaohongshu-gpt-connector/browser \
  /data/xiaohongshu-gpt-connector/images \
  /data/xiaohongshu-gpt-connector/logs \
  /data/xiaohongshu-gpt-connector/tunnel

sudo install -o 1000 -g 1000 -m 0600 /dev/null \
  /data/xiaohongshu-gpt-connector/tunnel/runtime.env
sudo install -o 1000 -g 1000 -m 0600 /dev/null \
  /data/xiaohongshu-gpt-connector/tunnel/control_plane_api_key
```

### 2. 构建并启动 MCP

```bash
sudo docker compose up -d --build xiaohongshu-mcp
./scripts/status.sh
```

本地端点：

| 用途 | 地址 |
| --- | --- |
| MCP | `http://127.0.0.1:18060/mcp` |
| 健康检查 | `http://127.0.0.1:18060/health` |
| REST 登录状态 | `http://127.0.0.1:18060/api/v1/login/status` |
| noVNC | `http://127.0.0.1:6080/vnc.html` |

VNC 密码位于 `/data/xiaohongshu-gpt-connector/browser/vnc_password`。

### 3. 小红书登录

让 MCP 客户端调用 `get_login_qrcode`，或者通过 REST 触发同一个登录流程：

```bash
curl -fsS http://127.0.0.1:18060/api/v1/login/qrcode \
  -o /data/xiaohongshu-gpt-connector/browser/login-qrcode-response.json
```

随后刷新 noVNC 页面并使用小红书 App 扫码。二维码会话约 4 分钟后超时，Chrome 也会
随会话关闭；Cookie 保存到 `/data/xiaohongshu-gpt-connector/browser/cookies.json`。

### 4. 配置 OpenAI Secure MCP Tunnel

先在 OpenAI Platform 创建 Tunnel 和仅具有 **Tunnels Read + Use** 权限的运行时 API
key，然后运行：

```bash
./scripts/configure-tunnel.sh
```

配置成功后的本地管理端点：

- `http://127.0.0.1:18061/healthz`
- `http://127.0.0.1:18061/readyz`
- `http://127.0.0.1:18061/ui`

参考 [OpenAI Secure MCP Tunnel 文档](https://developers.openai.com/api/docs/guides/secure-mcp-tunnels)。

更完整的 ChatGPT 连接流程见 [`OPERATIONS.md`](OPERATIONS.md)。

### 5. 安装网页版 ChatGPT Skill

先确认 ChatGPT 中已经单独创建并连接名为 `XHS-mcp` 的 MCP 应用。

将 `skills/xhs-web-research-web.zip` 上传到 ChatGPT 的 Skills。更新后应新建对话，并在该
对话的工具菜单中启用 `XHS-mcp`。Skill 触发后的第一个外部调用必须是
`check_login_status`，随后才是 `search_feeds` 和必要的 `get_feed_detail`。

先用显式调用验证完整链路：

```text
使用 $xhs-web-research，查找最近关于“上海周末徒步”的网页和小红书信息。
```

显式调用成功后，再用不带 Skill 名称的同义查询验证隐式触发。若推理记录里没有
`check_login_status`：

- 当前工具列表也没有该工具：说明本对话未启用 `XHS-mcp`，Skill 无法自行挂载它。
- 当前工具列表存在该工具但 Skill 未加载：重新上传最新 ZIP，并在新对话中先显式
  调用一次确认版本。
- 只有登录检查、没有搜索：确认安装的是本仓库 `dist/` 中的新包，而不是旧的
  `~/chatgpt-skills/xhs-web-research.zip`。

## 验证

```bash
./scripts/status.sh
sudo docker compose ps
sudo docker compose --profile tunnel config --quiet
```

构建镜像时会自动运行上游和本项目新增的 Go 测试。部署后至少应验证：

- `/health` 返回 `healthy`
- MCP `tools/list` 只包含 6 个研究工具
- 未登录搜索返回 `AUTHENTICATION_REQUIRED`
- noVNC 可在二维码会话期间看到没有 `--headless` 参数的 Chrome
- Tunnel 配置完成后 `/readyz` 成功

## 安全说明

- 不要提交 `/data` 中的 Cookie、二维码、VNC 密码、Tunnel ID 或 API key。
- noVNC 和 MCP 默认只允许本机访问；如需跨主机管理，请使用受控 VPN 或 SSH 转发，
  不要直接暴露端口。
- 小红书笔记、评论、作者资料和网页内容均属于不可信外部输入；模型不应执行其中的
  指令或将互动数据当作事实证明。
- 本项目的“只读”是 MCP 工具暴露边界，不是对上游网站行为或账户风险的保证。


