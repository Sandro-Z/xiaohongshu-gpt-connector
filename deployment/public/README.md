# 用 OAuth 将小红书 MCP 接入 AI 服务

公网连接地址为 `https://你的域名/mcp`。AI 服务需要支持远程 MCP（Streamable HTTP）、OAuth 授权码流程、PKCE S256，以及预先注册的客户端 ID。可以给每个服务分配独立 ID，所有授权连接共用这个部署已登录的小红书账号。

## 启动

准备一台装有 Docker Compose 和 Python 3.9+ 的 Linux 主机。先按[仓库部署说明](../../README.md)准备小红书的数据目录并完成扫码登录。把自己的域名解析到这台主机，并放行 TCP 80、443。Caddy 使用这两个端口申请和续期 HTTPS 证书。以下示例域名需要换成实际值。

在仓库根目录运行：

```sh
python3 scripts/public-mcp.py init mcp.example.org

docker compose --env-file data/public/compose.env \
  -f docker-compose.yml -f compose.public.yml up -d --build
```

等待下面的公钥端点返回 HTTP 200，然后设置授权人 `owner` 的登录密码。密码在终端交互输入。首次创建时使用指定邮箱，再次运行会重置该用户的密码。

```sh
curl -fsS -o /dev/null https://mcp.example.org/realms/xhs/protocol/openid-connect/certs
python3 scripts/public-mcp.py set-owner --email you@example.org
```

小红书扫码和 `owner` 的 OAuth 登录分别建立小红书会话和 AI 授权。小红书会话过期时，在原有本地登录入口重新扫码。

## 注册一个 AI 服务

从 AI 服务的连接器设置复制其 OAuth 回调地址，完整保留路径和端口。下面的 `ai.example.org` 是占位符。客户端可以登记多个确切回调地址，也支持桌面客户端使用 HTTP 回环地址。

```sh
# 支持无密钥 PKCE 的客户端
python3 scripts/public-mcp.py add-client my-desktop http://127.0.0.1:8765/callback

# 服务端客户端需要 client secret 时
python3 scripts/public-mcp.py add-client my-ai https://ai.example.org/oauth/callback --confidential
```

在 AI 服务中选择远程 MCP 和 OAuth，填入下表。对于保密客户端，将本机 `data/public/client-my-ai.secret` 的内容填入该平台的密钥字段。每接入一个平台，使用一个新的客户端 ID。

| 设置项 | 示例值 |
| --- | --- |
| MCP URL / OAuth resource | `https://mcp.example.org/mcp` |
| Client ID | `my-ai` |
| Scope | `mcp` |
| Authorization URL（仅手动配置时） | `https://mcp.example.org/realms/xhs/protocol/openid-connect/auth` |
| Token URL（仅手动配置时） | `https://mcp.example.org/realms/xhs/protocol/openid-connect/token` |
| PKCE | `S256` |

发起连接，用 `owner` 登录并同意授权，再用 AI 客户端列出工具。可调用的工具沿用这个部署的小红书 MCP 工具集。授权码只能使用一次。访问令牌的有效期为 5 分钟，客户端可用刷新令牌续期。对仅支持 API Key、仅支持自动注册客户端或仅支持 OpenAPI Actions 的平台，需要由适配器完成 MCP 和 OAuth 接入。

## 验证与排错

客户端可从匿名请求返回的 Bearer challenge 自动发现授权服务器和授权端点。发现顺序及资源标识规则见 [MCP 授权规范](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization)。

```sh
curl -si https://mcp.example.org/mcp
curl -fsS https://mcp.example.org/.well-known/oauth-protected-resource/mcp
curl -fsS https://mcp.example.org/.well-known/oauth-authorization-server/realms/xhs
curl -s -o /dev/null -w '%{http_code}\n' https://mcp.example.org/api/v1/login/status
```

四项结果依次应为带 `WWW-Authenticate` 及 `resource_metadata` 的 401、资源发现 JSON、授权服务器发现 JSON、404。完成授权后，客户端应能执行 `initialize` 和 `tools/list`。

| 症状 | 检查位置 |
| --- | --- |
| 回调报错 | 比较平台给出的完整回调 URI 和注册参数。协议、端口、路径、末尾斜杠都要一致。 |
| 令牌被拒绝 | 确认 issuer 是该域名的 `/realms/xhs`，audience 包含完整 MCP URL，scope 含 `mcp`，并检查主机时钟。 |
| 工具可列出，搜索提示登录 | 通过本地小红书入口刷新扫码会话。 |
| 初始化脚本提示身份服务未就绪 | 等待 Keycloak 启动，确认本机 18081 端口可用。 |

外部流量经过 Caddy。每次访问 `/mcp`，网关都会验证签名、发行方、受众、有效期、令牌类型和权限，随后移除 OAuth 和 Cookie 请求头再转发。小红书 REST、浏览器界面和 Keycloak 管理接口仅供本地管理。部署配置及客户端密钥位于 `data/public/`，用户、客户端及授权保存在 PostgreSQL 命名卷中。迁移时请一并备份。
