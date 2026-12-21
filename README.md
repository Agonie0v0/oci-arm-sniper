<p align="left">
  <img src="assets/icon.svg" width="56" height="56" alt="OCI ARM Sniper" />
</p>

# OCI ARM Sniper

Oracle Cloud Infrastructure (OCI) ARM 实例自动抢购与可视化管理平台。采用 **Go + React 前后端分离** 架构，单容器精简打包，原生支持 `linux/amd64` 与 `linux/arm64` 多架构部署，内置 **Apple 液态玻璃（Liquid Glass）浅色/暗色双主题** 与 **全局 OCI API 频率守卫**。

---

## 核心特性

- **直调 OCI Compute API**：直接调用官方 `LaunchInstance` 接口，单次探测耗时 < 1 秒，彻底摆脱 Resource Manager / Terraform 的冷启动延迟与状态文件负担。
- **全局 OCI API 频率守卫（防风控核心）**：
  - **全客户端禁用 SDK 隐式重试**：`Compute` / `VirtualNetwork` / `Identity` 统一绑定 `NoRetryPolicy`，杜绝底层遇到 `429` 时静默狂刷。
  - **全局请求错峰 & 小时预算硬上限**：任意发往甲骨文云的请求间隔默认至少 `1500ms`，全进程每小时默认硬上限 `60 次`（涵盖下单、查活、探测、预检、测试、查 IP），达上限后自动暂停等待配额恢复。
  - **全局 429 熔断共享**：任意接口触发 `429` 即刻进入全局冷静期（默认 `900s`），自动拦截全部手动按钮并禁止「立即探测」硬冲。
  - **大幅削减冗余调用**：抢机循环仅首轮及每 `10 轮 / 30 分钟` 复查一次存活实例；云端资源探测结果本地缓存 `10 分钟`（重复点击 0 次 OCI 请求）；操作按钮内置防连点冷却与并发去重。
- **Apple 液态玻璃（Liquid Glass）双色控制台**：
  - 支持 **浅色 / 暗色 / 跟随系统** 一键切换，左侧方案列表 + 顶部 4 步抢机流水线 + 频率守卫监控卡 + SSE 实时终端日志。
- **可视化多套预选配置（零手抄 OCID）**：
  - 内置 `ARM 2C 12G`、`ARM 4C 24G`、`ARM 1C 6G`、`AMD 1C 1G` 快捷规格模板与保守/稳健/标准三档重试节奏；
  - 一键拉取云端 Region、可用域 (AD)、容错域 (FD)、公有子网与最新 ARM64 镜像下拉直选；
  - 支持浏览器内一键生成 **Ed25519 SSH 密钥对**（自动填入公钥并提供 `.pem` 私钥下载）；运行中修改方案保存即**自动热重启**生效。
- **Telegram & 企业微信双通道通知**：
  - 支持抢机成功（自动等待开机并反查公网/私网 IP）、致命错误止损、定时上限结束与可选定时心跳推送；
  - 企业微信同时支持 **群机器人 Webhook** 与 **自建应用** 双模式；Telegram 支持自定义 `API Base` 与 HTTP/SOCKS5 代理。
- **安全与单实例保护**：
  - 首次访问初始化管理员密码（bcrypt 哈希 + `HttpOnly` Session Cookie + 登录 IP 防爆破限流）；
  - OCI 私钥以 `0600` 权限落盘且接口永不明文回显；内置 OS 级独占文件锁防止多实例冲突。

---

## Docker 一键部署（Debian / Ubuntu / 飞牛 fnOS 等）

### 前置条件

已安装 Docker Engine 与 Docker Compose 插件（执行 `docker compose version` 可正常输出）。

### 方式一：直接拉取多架构预构建镜像（推荐）

镜像地址：`ghcr.io/agonie0v0/oci-arm-sniper:latest`（自动匹配 `linux/amd64` 与 `linux/arm64`）。

```bash
mkdir -p ~/oci-arm-sniper && cd ~/oci-arm-sniper
curl -fsSLO https://raw.githubusercontent.com/Agonie0v0/oci-arm-sniper/main/docker-compose.yml

# 如需在局域网（如飞牛 NAS / 群晖）或公网直接通过 IP:38472 访问，先修改 ports：
# 将 "127.0.0.1:38472:8080" 改为 "38472:8080"

docker compose up -d
docker compose logs -f
```

### 方式二：克隆仓库并在本地构建

```bash
git clone https://github.com/Agonie0v0/oci-arm-sniper.git
cd oci-arm-sniper
docker compose up -d --build
```

### 日常更新镜像

```bash
docker compose pull && docker compose up -d
```

> 飞牛 fnOS 等图形化 NAS 面板中，点击 Compose 项目的 **更新镜像 / 重新构建** 并重启容器后，在浏览器按 **`Ctrl + F5`** 强制刷新即可加载最新前端界面。

---

## 端口、环境变量与数据持久化

### 端口修改说明

默认 `docker-compose.yml` 映射宿主机不常见端口 **`38472`** 到容器内 `8080`：

- **仅本机 / SSH 转发 / Caddy 反代（默认最安全）**：`"127.0.0.1:38472:8080"`
- **局域网 NAS 或公网直连**：`"38472:8080"`（请同步在 `ufw` / 云安全组放行 `38472/tcp`）
- **自定义其他端口**：只改冒号左边的宿主机端口（如 `"49182:8080"`），**不要改动冒号右侧的 `:8080` 和 `LISTEN_ADDR=0.0.0.0:8080`**，以免影响容器健康检查；改完执行 `docker compose up -d` 自动重建生效。

### 环境变量一览

| 变量名 | 默认值（Docker） | 说明 |
| --- | --- | --- |
| `LISTEN_ADDR` | `0.0.0.0:8080` | 容器内后端 HTTP 监听地址（保持 `8080` 即可） |
| `DATA_DIR` | `/data` | 配置、私钥（`/data/keys`）与轮转日志（`/data/logs`）目录 |
| `STATIC_DIR` | `/app/dist` | 前端静态构建产物目录 |
| `ADMIN_PASSWORD` | 空 | 可选，仅首次启动未初始化密码时生效；留空则首次打开网页自行设置 |
| `TZ` | `Asia/Shanghai` | 容器时区 |

- 健康检查端点：`GET http://127.0.0.1:8080/api/health`
- 持久化目录：宿主机 `./data` 挂载至容器 `/data`，包含 `config.json`、`keys/oci_api_key.pem`、`logs/sniper.log`，升级镜像不会丢失任何配置与密钥。

---

## 安全访问方式

### 方式一：SSH 端口转发（推荐公网 VPS，无需域名）

在本地电脑终端执行：

```bash
ssh -N -L 38472:127.0.0.1:38472 root@your-debian-server
```

然后浏览器打开 `http://127.0.0.1:38472`。

### 方式二：Caddy 自动 HTTPS 反向代理（推荐公网域名访问）

在 `/etc/caddy/Caddyfile` 中添加：

```caddyfile
sniper.example.com {
    reverse_proxy 127.0.0.1:38472 {
        # 关闭缓冲以确保 SSE 实时日志流畅推送
        flush_interval -1
    }
}
```

重载 Caddy 即可自动签发并续期 HTTPS 证书：

```bash
sudo systemctl reload caddy
```

### 方式三：局域网 NAS / 防火墙白名单直连

将 `docker-compose.yml` 中的 `ports` 改为 `"38472:8080"` 并重启容器，即可在局域网浏览器打开 `http://<NAS_IP>:38472`。

---

## Web 面板使用指南（5 步上手）

1. **设置管理员密码**：首次打开网页设置登录密码（至少 6 位）；右上角可随时切换 **跟随系统 / 浅色 / 暗色** 液态玻璃主题。
2. **配置 OCI 凭据与频率保护（「OCI 凭据」页）**：
   - 将 OCI 控制台生成的 `~/.oci/config` 内容粘贴进解析框，点击 **解析填充**；
   - 选择或粘贴 `.pem` API 私钥并点击 **上传并保存私钥**（后端自动以 `0600` 权限落盘，不回显原文）；
   - 点击 **测试连接** 验证租户连通性并查看账号已有实例；
   - 可在下方 **全局 OCI 访问频率保护** 卡片中按需调整每小时总请求上限（默认 `60`）、全局请求错峰（默认 `1500ms`）与各类冷却时长。
3. **选择或微调预选方案（「预选配置」页）**：
   - 直接选用内置的 `东京 ARM 2C 12G` / `4C 24G` / `1C 6G` 方案，或在左侧点击 **+ 添加方案** 新建；
   - 点击 **拉取云端资源**，通过下拉菜单选择 **可用域 (AD)**、**容错域 (FD，建议留空自动)**、**公有子网** 与 **ARM64 系统镜像**（结果自动缓存 10 分钟，期间复查 0 次 OCI 请求）；
   - 粘贴已有 SSH 公钥，或点击 **一键生成 Ed25519 密钥对** 并立即下载私钥保存；
   - 选择重试节奏（`极度保守 10~20 分钟` / `稳健推荐 3~6 分钟` / `标准均衡 60~120 秒`）并点击 **保存方案**。
4. **配置通知渠道（「通知中心」页）**：
   - 启用 **Telegram**（填 `Bot Token` 与 `Chat ID`，支持自定义反代与代理）和/或 **企业微信**（切换 **群机器人 Webhook** 或 **自建应用**）；
   - 点击 **发送测试通知**，确认手机/桌面正常收到消息与延迟回执后保存。
5. **预检并启动抢机（「概览」页）**：
   - 点击顶部 **预检**，确认凭据、可用域、子网、镜像与同名实例检查全部绿勾；
   - 点击 **开始抢机**，在顶部流水线、**OCI API 频率守卫** 卡片与底部 **实时运行日志** 中随时观察进度；
   - 抢到后顶部和概览页会高亮展示 **公网 IP**、**内网 IP**、**实例 OCID** 与一键复制 `ssh ubuntu@<公网IP>` 命令，同时推送 TG/企业微信通知。

---

## 常见问题（FAQ）

- **局域网打开 `http://NAS_IP:38472` 提示 `ERR_CONNECTION_REFUSED`？**
  - 检查 `docker-compose.yml` 的 `ports` 是否带有 `127.0.0.1:` 前缀；局域网访问请去掉前缀改为 `"38472:8080"` 后重新 `docker compose up -d`。
- **为什么最小抢机间隔限制在 `60 秒` 以上，还有每小时请求上限？**
  - OCI 免费号对高频刷接口非常敏感。强制 `≥60s` 下限、默认 `180~360s` 抖动与 `60 次/小时` 全局预算可有效防止触发 `429` 限流与风控；若确实需要调整小时上限，可在「OCI 凭据 → 全局访问频率保护」中自行修改。
- **修改代码或配置后需要重启吗？**
  - **在 Web 面板修改配置**：保存即热生效，若当前正在抢机，修改激活方案会自动平滑重启抢机循环，无需重启容器；
  - **本地开发修改代码**：推荐使用下方热重载方式自动重启。

---

## 本地开发与自动热重启

### 方式一：Docker Compose 一键热重载（推荐）

```bash
docker compose -f docker-compose.dev.yml up
```

- **Go 后端**：挂载 `./backend`，通过 `air`（[backend/.air.toml](backend/.air.toml)）监听 `.go` 文件修改自动重新编译重启（`:8080`）。
- **React 前端**：挂载 `./frontend`，运行 Vite Dev Server 自动 HMR 热更新（`:5173`，自动将 `/api` 代理至后端）。

### 方式二：宿主机本地启动（Air + Vite HMR）

```bash
# 终端 1：Go 后端自动热重启
go install github.com/air-verse/air@latest
cd backend && air -c .air.toml

# 终端 2：React 前端热更新
cd frontend && npm ci && npm run dev
```

### 本机 Go 交叉编译（`linux/amd64` & `linux/arm64`）

**PowerShell 7 (Windows)**：

```powershell
Set-Location backend

$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-amd64 ./cmd/server

$env:GOARCH="arm64"
go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-arm64 ./cmd/server
```

**Bash (Linux / macOS)**：

```bash
cd backend
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-amd64 ./cmd/server
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-arm64 ./cmd/server
```
