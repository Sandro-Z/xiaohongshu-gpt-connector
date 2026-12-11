# Xiaohongshu GPT Connector

把小红书的只读检索接入 ChatGPT 或其他 MCP 客户端。用自己的小红书账号扫码登录后，可以按关键词找笔记，读取正文、评论和作者资料。登录使用容器里的独立 Chrome，日常浏览器可以照常使用。

例如，想查「手冲咖啡研磨度」时，先用 `search_feeds` 找到相关笔记，再用 `get_feed_detail` 读取选中的原文和评论。引用时保留笔记链接，并区分作者的做法和评论区的个人体验。

## 选择接入方式

| 使用场景 | 接入方式 |
| --- | --- |
| 在部署主机上使用 MCP 客户端 | 连接 `http://127.0.0.1:18060/mcp`，传输方式选 Streamable HTTP。 |
| 从 ChatGPT 连接自己的部署 | 先完成下方的本机登录，再配置 OpenAI Secure MCP Tunnel。隧道从主机发起出站 HTTPS 连接。[隧道配置](#接入-chatgpt) |
| 接入支持远程 MCP 和 OAuth 的服务 | 自建服务的地址格式为 `https://<你的域名>/mcp`。由账号所有者完成 OAuth 授权。[公网 OAuth 部署指南](deployment/public/README.md) |

每个部署的授权客户端共用该部署已登录的小红书账号。公网 OAuth 管理谁可以调用连接器，小红书扫码建立读取笔记所需的会话。

## 本机启动

准备一台 Linux 主机，安装 Git、Docker Engine 和 Docker Compose v2，并确认可以在 `/data` 下创建目录。默认容器用户的 UID 和 GID 均为 `1000`。

```bash
git clone https://github.com/Sandro-Z/xiaohongshu-gpt-connector.git
cd xiaohongshu-gpt-connector

data_dir=/data/xiaohongshu-gpt-connector
sudo install -d -o 1000 -g 1000 -m 0750 \
  "$data_dir/browser" "$data_dir/images" "$data_dir/logs" "$data_dir/tunnel"

for name in runtime.env control_plane_api_key; do
  file="$data_dir/tunnel/$name"
  sudo test -e "$file" || sudo install -o 1000 -g 1000 -m 0600 /dev/null "$file"
done

sudo docker compose up -d --build xiaohongshu-mcp
curl -fsS http://127.0.0.1:18060/health
```

### 首次登录

1. 在 MCP 客户端调用 `get_login_qrcode`。也可以在主机终端运行下面的命令，触发同一个登录流程。
2. 打开本机的 [noVNC 浏览器桌面](http://127.0.0.1:6080/vnc.html)，用小红书 App 扫码。Chrome 按请求启动，打开二维码前看到空桌面是正常现象。二维码约四分钟过期，过期后重新请求即可。
3. 调用 `check_login_status` 确认登录成功。若之后读取笔记时收到 `AUTHENTICATION_REQUIRED`，在同一部署上重新扫码。

```bash
curl -fsS http://127.0.0.1:18060/api/v1/login/qrcode -o /dev/null
```

MCP 和 noVNC 默认只监听主机回环地址。在另一台电脑上操作时，可以通过 SSH 转发 noVNC 端口，然后在本机浏览器中打开上面的链接。

## 可用工具

| 工具 | 用途 |
| --- | --- |
| `check_login_status` | 确认当前小红书会话是否已登录。 |
| `get_login_qrcode` | 启动扫码登录流程。 |
| `list_feeds` | 浏览首页推荐的笔记。 |
| `search_feeds` | 按关键词查找笔记。 |
| `get_feed_detail` | 读取选中笔记的详情和评论。 |
| `user_profile` | 查看作者的公开资料和笔记。 |

研究模式只注册这六个工具。发布笔记、发表评论、点赞和收藏均不在这个 MCP 接口的能力范围内。

## 接入 ChatGPT

在 OpenAI Platform 创建隧道，关联目标项目和 ChatGPT 工作区，并准备具有 **Tunnels Read + Use** 权限的运行时凭据。在部署主机的仓库根目录运行配置脚本。

```bash
./scripts/configure-tunnel.sh
curl -fsS http://127.0.0.1:18061/readyz
```

在 ChatGPT 中添加 Tunnel 连接，命名为 `XHS-mcp`。先确认客户端能发现上表中的六个工具，再在当前对话启用这个连接。[完整连接步骤](OPERATIONS.md)

若需要 ChatGPT 在查资料时结合网页与小红书，可以上传仓库自带的 [网页端 Skill 压缩包](skills/xhs-web-research-web.zip)。上传后新建对话并启用 `XHS-mcp`。例如，发送「查一下手冲咖啡研磨度，结合网页资料和两篇小红书笔记，给出原文链接」。在工具记录中应能依次看到登录检查、搜索和笔记详情读取。

## 状态检查与数据位置

```bash
./scripts/status.sh
sudo docker compose ps
sudo docker compose --profile tunnel config --quiet
```

| 检查项 | 本机地址或位置 |
| --- | --- |
| MCP 服务健康状态 | `http://127.0.0.1:18060/health` |
| 小红书登录状态 | `http://127.0.0.1:18060/api/v1/login/status` |
| 隧道就绪状态 | `http://127.0.0.1:18061/readyz` |
| 浏览器会话、图片、日志和隧道配置 | `/data/xiaohongshu-gpt-connector/` |

若 ChatGPT 没有调用 `check_login_status`，先检查当前对话是否启用了 `XHS-mcp`。如果本机健康检查成功而远程调用失败，再检查隧道就绪状态。登录会话和隧道凭据应保存在主机的数据目录。笔记和评论来自第三方，互动数量不能验证其中的说法。

## 来源与许可

项目基于上游小红书 MCP，增加了只读工具筛选、登录状态检查、独立浏览器环境及 ChatGPT 隧道配置。容器构建时会运行 Go 测试。分发时须保留各组件的许可证、NOTICE 和已修改文件的变更说明。上游源码、版本记录、许可证和 NOTICE 保存在 [upstream/](upstream/)。

| 组件 | 固定版本 | 本项目中的作用 | 是否修改 | 许可证 |
| --- | --- | --- | --- | --- |
| [xpzouying/xiaohongshu-mcp](https://github.com/xpzouying/xiaohongshu-mcp) | `6fb866a7db4e3dcce8dc00a0dde07370f3b12946` | 小红书登录、搜索、笔记读取、浏览器自动化和 MCP 基础服务 | 是 | Apache-2.0 |
| [openai/tunnel-client](https://github.com/openai/tunnel-client) | `v0.0.12` / `881c9a8fed7cccbe6607cd419863bbca506b8215` | 将本机私有 MCP 通过出站连接接入 OpenAI | 否；使用官方镜像并固定 digest | Apache-2.0 |
| [noVNC](https://github.com/novnc/noVNC)、[x11vnc](https://github.com/LibVNC/x11vnc)、Xvfb、Fluxbox、websockify、Supervisor | 由运行时镜像的软件包仓库解析 | 提供隔离的 X11 桌面和浏览器观察界面 | 仅编排配置 | 各项目各自许可证 |
| Docker / Docker Compose | 主机安装版本 | 构建、网络、卷、健康检查和生命周期管理 | 仅 Compose 配置 | 各项目各自许可证 |

本项目为非官方工具，与小红书及 OpenAI 无隶属关系。使用时应遵守平台的访问限制和账号规则。[项目许可证](LICENSE)
