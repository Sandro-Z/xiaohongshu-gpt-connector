# 小红书研究连接器运维

代码位于 `/home/sandro/xiaohongshu-gpt-connector`，持久化数据全部位于
`/data/xiaohongshu-gpt-connector`。MCP 只暴露读取和登录工具，不包含发布、评论、
点赞或收藏。

## 本地端点

- MCP：`http://127.0.0.1:18060/mcp`
- 健康检查：`http://127.0.0.1:18060/health`
- 独立有头浏览器：`http://127.0.0.1:6080/vnc.html`
- noVNC 密码：`/data/xiaohongshu-gpt-connector/browser/vnc_password`
- Secure Tunnel 管理界面（配置后）：`http://127.0.0.1:18061/ui`

运行 `scripts/status.sh` 可检查 MCP、登录和隧道状态。首次登录可由模型调用
`get_login_qrcode`，也可以在 noVNC 页面观察独立浏览器。Cookies 持久化在
`/data/xiaohongshu-gpt-connector/browser/cookies.json`。

## 完成 OpenAI Secure Tunnel 认证

1. 在 `https://platform.openai.com/settings/organization/tunnels` 创建 tunnel，关联目标
   ChatGPT workspace 和 Platform organization，复制 `tunnel_id`。
2. 在 `https://platform.openai.com/settings/organization/api-keys` 创建受限的运行时 API key，
   只授予 Tunnels Read + Use。
3. 运行 `scripts/configure-tunnel.sh`，按提示输入 tunnel ID 和运行时 key。Key 只会写入
   `/data/xiaohongshu-gpt-connector/tunnel/control_plane_api_key`（权限 0600），不会写进代码、
   Compose 或命令行参数。
4. 等 `http://127.0.0.1:18061/readyz` 返回成功后，在 ChatGPT 设置中启用 Developer mode，
   打开 Plugins，新增连接，Connection 选择 Tunnel，并选择同一个 tunnel。
5. ChatGPT 创建连接后，从浏览器地址复制 `plugin_asdk_app...` 技术 ID。将该 ID 提供给
   Codex，以生成插件 `.app.json` 并完成网页/客户端统一绑定。

Secure Tunnel 只发起到 OpenAI 的出站 HTTPS；本机 MCP 和 noVNC 端口都只绑定在
`127.0.0.1`。
