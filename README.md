# OCI ARM Sniper

Oracle Cloud Infrastructure (OCI) ARM 实例自动抢购与可视化管理面板，单容器集成 Go 后端与 React Web UI，开箱支持 `linux/amd64` 与 `linux/arm64` 多架构部署。

## 核心特性

- **直调 OCI Compute API**：直接调用官方 Compute API 创建实例，无需额外安装 `oci-cli` 或依赖易失效的外部脚本，资源占用极低。
- **Web 多套预选配置**：可视化管理多套实例规格方案（OCPU / 内存 / 启动卷 / 镜像 / 子网 / AD），一键切换与持久化保存。
- **一键云端资源探测**：填入 API 凭据后自动拉取 Compartment、Availability Domain、Subnet、ARM 镜像等云端资源，无需手动拼接 OCID。
- **Telegram & 企业微信双通道通知**：抢机成功、配额受限或关键异常实时推送，支持面板内一键发送测试通知。
- **SSE 实时日志**：通过 Server-Sent Events 在浏览器内流式输出抢机日志与 API 响应，实时掌握执行状态。
- **多架构 Docker 镜像**：GitHub Actions 自动构建并发布 `linux/amd64` 与 `linux/arm64` 双架构镜像至 GHCR，兼容 x86_64 与 ARM64（如树莓派、OCI ARM 宿主机等）Debian/Ubuntu 服务器。

---

## Debian Docker 一键部署

### 前置条件

确保服务器已安装 Docker Engine 与 Docker Compose 插件（`docker compose version` 可正常输出）。

### 方式一：直接拉取预构建多架构镜像（推荐）

镜像地址：`ghcr.io/agonie0v0/oci-arm-sniper:latest`（自动匹配 `linux/amd64` / `linux/arm64`）。

```bash
mkdir -p ~/oci-arm-sniper && cd ~/oci-arm-sniper
curl -fsSLO https://raw.githubusercontent.com/Agonie0v0/oci-arm-sniper/main/docker-compose.yml

# 启动服务（自动拉取对应架构镜像）
docker compose up -d

# 查看运行状态与健康检查
docker compose ps
docker compose logs -f
```

### 方式二：克隆仓库并在本地构建

```bash
git clone https://github.com/Agonie0v0/oci-arm-sniper.git
cd oci-arm-sniper

# 本地多阶段编译并启动
docker compose up -d --build
```

### 管理员密码初始化

支持两种方式设置 Web 面板管理密码：

1. **首次访问界面初始化（默认）**：无需修改环境变量，启动后打开 Web 面板即可在引导页设置管理员密码。
2. **环境变量预置**：编辑 `docker-compose.yml`，取消 `ADMIN_PASSWORD` 行注释并填入强密码，再执行 `docker compose up -d`（仅在首次启动且未初始化密码时生效）。

### 环境变量与数据持久化

| 变量名 | 默认值（Docker） | 说明 |
| --- | --- | --- |
| `LISTEN_ADDR` | `0.0.0.0:8080` | 后端 HTTP 监听地址（本地默认 `:8080`） |
| `DATA_DIR` | `/data` | 配置、密钥与日志存储目录（本地默认 `./data`） |
| `STATIC_DIR` | `/app/dist` | 前端静态构建产物目录，存在时自动托管 React SPA |
| `ADMIN_PASSWORD` | 空 | 可选，首次启动时初始化管理密码 |
| `TZ` | `Asia/Shanghai` | 容器时区 |

- 健康检查端点：`GET http://127.0.0.1:8080/api/health`
- 持久化目录：宿主机 `./data` 挂载至容器 `/data`（包含密钥 `/data/keys` 与日志 `/data/logs`），请妥善备份并限制目录权限（如 `chmod 700 ./data`）。
- 日常更新镜像：

```bash
docker compose pull && docker compose up -d
```

---

## 安全访问说明

默认 `docker-compose.yml` 将服务映射到宿主机不常见端口 `38472`（且仅绑定回环地址 `127.0.0.1:38472`），避免管理面板直接暴露在公网 HTTP 下。

### 方式一：SSH 端口转发（最安全，无需域名）

在本地电脑终端执行：

```bash
ssh -N -L 38472:127.0.0.1:38472 root@your-debian-server
```

然后在本地浏览器打开 `http://127.0.0.1:38472`。

### 方式二：Caddy 自动 HTTPS 反向代理（推荐公网访问）

确保域名已解析至 Debian 服务器，安装 Caddy 后在 `/etc/caddy/Caddyfile` 中添加：

```caddyfile
sniper.example.com {
    reverse_proxy 127.0.0.1:38472 {
        # 关闭缓冲以确保 SSE 实时日志流畅推送
        flush_interval -1
    }
}
```

重载 Caddy 即可自动申请并续期 HTTPS 证书：

```bash
sudo systemctl reload caddy
```

### 方式三：端口直连（仅限受信任内网或已配置防火墙）

如需直接通过 `http://服务器IP:38472` 访问，可将 `docker-compose.yml` 中的端口映射修改为 `"38472:8080"`（冒号右侧容器端口 `8080` 保持不变），执行 `docker compose up -d` 重建生效，并务必通过 `ufw` / 云安全组放行 `38472/tcp` 且限制来源 IP。

---

## Web 面板使用 4 步指南

1. **配凭据**：登录面板后进入凭据配置，填写 OCI 的 Tenancy OCID、User OCID、Fingerprint、Region，并上传或粘贴 API 私钥（`.pem`）。
2. **拉取资源选预设**：点击一键云端资源探测，自动获取 Compartment、可用域（AD）、子网与 ARM 镜像列表；据此创建或勾选所需的预选方案（例如 `VM.Standard.A1.Flex` 4 OCPU / 24 GB 内存）。
3. **测通知**：在通知设置中填入 Telegram（Bot Token + Chat ID）和/或企业微信群机器人 Webhook，点击「发送测试」确认消息可正常送达。
4. **开抢**：确认轮询间隔与目标配置后启动任务，在 SSE 实时日志视图中观察每次尝试与抢机结果。

---

## 本地开发与自动热重启

### 方式一：Docker Compose 一键热重载（推荐）

无需在宿主机安装 Go 或 Node.js，直接启动双服务开发环境：

```bash
docker compose -f docker-compose.dev.yml up
```

- **后端热重载**：挂载 `./backend`，通过 `air`（配置见 `backend/.air.toml`）监听 `.go` 文件改动并自动重新编译重启，监听 `http://127.0.0.1:8080`。
- **前端热更新**：挂载 `./frontend`，运行 Vite Dev Server（HMR），通过 `VITE_API_TARGET=http://backend:8080` 将 `/api` 自动代理到后端，访问 `http://127.0.0.1:5173`。

### 方式二：宿主机本地启动（Air + Vite HMR）

1. **启动后端（自动热重启）**：

```bash
go install github.com/air-verse/air@latest
cd backend
air -c .air.toml
```

修改 `backend/` 下任意 `.go` 文件时，`air` 会自动重新编译 `./cmd/server` 至 `./tmp/server` 并重启服务。

2. **启动前端（Vite HMR）**：

```bash
cd frontend
npm ci
npm run dev
```

前端默认运行在 `http://127.0.0.1:5173`，修改代码自动热更新并将 `/api` 代理至本地后端 `:8080`。

### 本机 Go 交叉编译（`linux/amd64` & `linux/arm64`）

**PowerShell 7 (Windows)**：

```powershell
Set-Location backend

# 编译 linux/amd64
$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="amd64"
go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-amd64 ./cmd/server

# 编译 linux/arm64
$env:CGO_ENABLED="0"; $env:GOOS="linux"; $env:GOARCH="arm64"
go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-arm64 ./cmd/server
```

**Bash (Linux / macOS)**：

```bash
cd backend

# 编译 linux/amd64
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-amd64 ./cmd/server

# 编译 linux/arm64
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ./bin/oci-sniper-linux-arm64 ./cmd/server
```
