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
5. 将新连接命名为 `XHS-mcp`，检查 ChatGPT 发现的工具中至少包含
   `check_login_status`、`search_feeds` 和 `get_feed_detail`。
6. 构建并上传独立网页版 Skill：

   ```bash
   ./scripts/build-chatgpt-skill.sh
   ```

   上传 `dist/xhs-web-research.zip` 后新建对话，并在该对话的工具菜单中启用
   `XHS-mcp`。Skill 可以指导模型自动调用已挂载的工具，但不能自行把未启用的 MCP
   连接加入当前对话。

## 验证 Skill 到 MCP 的调用链

先显式调用，排除隐式触发的不确定性：

```text
使用 $xhs-web-research，搜索“北京亲子博物馆”，同步读取网页和小红书证据。
```

正常调用顺序应至少包含：

1. `XHS-mcp.check_login_status`
2. `XHS-mcp.search_feeds`
3. 对相关搜索结果调用 `XHS-mcp.get_feed_detail`

如果第一步都没有出现，检查当前对话的工具列表。工具列表中没有
`check_login_status` 时，问题是 `XHS-mcp` 没有挂载到本对话，不是 Skill 推理规则；
从工具菜单启用连接后新建对话再试。如果工具存在但仍未调用，重新上传最新 ZIP，
并确认 Skill 的详情中显示“查询时先调用 XHS-mcp”。

Secure Tunnel 只发起到 OpenAI 的出站 HTTPS；本机 MCP 和 noVNC 端口都只绑定在
`127.0.0.1`。
