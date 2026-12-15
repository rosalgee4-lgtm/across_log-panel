# Access Log Analytics

> 专为 ClickHouse `default.access_log` 用户访问日志量身打造的高性能、可视化查询与全链路深度分析系统。
> 原生支持通过 8123 端口 HTTP 协议连接，可在 Web 面板动态配置并热重载数据库地址。

本仓库 fork 自 [Grandova/across_log-panel](https://github.com/Grandova/across_log-panel)，在其基础上增加了两项功能：

- **用户 IP 归属与跨省标记**：用离线 IP 归属地库识别每个用户用过的 IP 在哪个省，标出跨省使用的用户。
- **AI 接入 (MCP)**：让支持 MCP 的 AI 助手用只读工具直接查询访问日志。

---

## ⚡ Linux 一键安装命令 (推荐)

在任意 Linux 服务器（Ubuntu / Debian / CentOS / Rocky Linux / AlmaLinux / Alpine，x86_64 架构）上以 root 权限执行：

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/rosalgee4-lgtm/across_log-panel/main/install.sh)"
```

> **自动化部署特性**：
> - 纯净直连下载，无任何第三方镜像依赖，专为海外服务器环境优化；
> - 自动释放端口与平滑替换，安装单一 Linux 二进制程序（约 56 MB，内含前端界面、IPv4 归属地库和所属网络数据）到 `/usr/local/bin/access-log-analytics`；
> - 自动注册并启动 `systemd` 后台守护服务 `access-log-analytics`（开机自启、崩溃自动重启）；
> - 安装便捷终端管理命令 `access-log`。

首次安装会在终端询问管理员用户名、新密码及确认密码，输入密码时不回显。无需手动编辑配置文件；密码仅以 Bcrypt 哈希保存。已有安装会询问是否修改账号，直接回车保留原账号和数据库配置。系统没有通用默认密码。

安装完成后直接访问：
- **Web 访问地址**：安装完成后分别显示本机、局域网、公网 IPv4 / IPv6 地址，端口使用实际配置值（默认 8080）。无法探测的地址会明确显示“未检测到”。
- **管理员登录**：使用首次安装时自行配置的账号与密码；登录后可在「系统设置 → 管理员账号」修改。
- **ClickHouse 配置**：登录后点击左侧菜单 **「系统设置」**，填写您的 ClickHouse 8123 端口地址，点击测试连接并保存即可！

---

## 🔄 一键平滑更新 / 升级

升级时重新执行安装命令，同时更新主程序和 `access-log` 管理菜单。账号修改提示处直接回车即可保留现有账号：

```bash
bash -c "$(curl -fsSL https://raw.githubusercontent.com/rosalgee4-lgtm/across_log-panel/main/install.sh)"
```

升级不会改动已有的账号、数据库连接和审计日志。两项新功能各有一个需要手动完成的可选步骤：

- **早期版本升级上来的安装**：最早的两个版本（2026-10-01 之前）自带默认账号 `admin` / `admin123` 和写在代码里的登录签名密钥，两者都已公开。现在的版本不再使用那两个密钥，默认密码也无法登录；升级时如果检测到仍是默认密码，安装脚本会要求重新设置账号。那两个版本还有一个无需登录的“测试连接”接口可能泄露过 ClickHouse 密码，当时对外可访问的安装建议同时更换数据库密码。
- **IPv6 归属识别与省份交叉比对**：这两个库体积较大，不随安装下发，需要时运行 `access-log ipdb` 下载，详见下文「用户 IP 归属」。
- **AI 接入**：MCP 接口默认关闭，需要时按下文「AI 接入 (MCP)」生成令牌并开启。

---

### 快捷管理命令
```bash
access-log            # 打开交互式管理菜单
access-log account    # 修改/重设管理员用户名和密码（root 权限）
access-log address    # 显示局域网和公网访问地址
access-log ipdb       # 下载/更新可选的 IP 库（IPv6 归属地、省份交叉比对）
access-log status     # 查看当前运行状态
access-log restart    # 重启面板服务
access-log logs       # 实时跟踪运行日志
access-log stop       # 停止面板服务
access-log start      # 启动面板服务
access-log config     # 编辑环境配置文件
access-log uninstall  # 卸载面板服务
```

### 修改管理员账号或密码

- **终端**：运行 `access-log account`，输入新的用户名和密码并确认。此命令需要 root 权限，可用于忘记登录密码时重设账号；不需要旧密码。正在运行的服务会短暂停止，保存后自动启动，数据库配置保持不变。
- **网页**：进入「系统设置 → 管理员账号」，验证当前密码后保存。新密码留空可只修改用户名。
- 两种方式都会使旧登录失效，重启后仍使用新账号。密码需要 8–72 字节，终端不会打印或回显密码。

运行 `access-log address` 可重新查询访问地址。公网 IP 探测失败不会阻止安装；公网访问仍需放行配置端口，NAT 环境还需设置端口转发。

---

## 🌟 核心特性

- **专注于用户访问日志分析**：区别于通用数据库管理后台，围绕 **域名 (Host) ↔ 用户 (UID) ↔ 客户端 IP ↔ 服务节点 (Node) ↔ 原始流水** 构建闭环数据钻取。
- **全链路下钻体系 (Drill-Down Matrix)**：
  - **Host 排行**：自定义 Top N（Top 10 ~ 500 及自定义），点击任意域名直达该 Host 专属画像。
  - **Host 详情**：秒级统计总 PV、UV、IP 数、服务节点数及访问该域名的 Top UID 排行列表。
  - **UID 深度画像**：查看用户总访问量、访问过的所有 Host 排行、使用过的 IP 列表及按时间倒序的全量明细流水。
  - **域名反查 UID**：输入域名反查是哪些 UID 访问过，支持**域名及子域名自动级联匹配**（如 `youtube.com` 级联 `*.youtube.com`）、精确匹配与模糊包含匹配。
  - **用户 IP 归属与跨省标记**：列出每个 UID 用过的全部客户端 IP，用内置的离线 IP 归属地库识别省份、城市与运营商；IP 落在两个及以上境内省份的用户，在 UID 前标出「跨省」，可只看跨省用户、按省份筛选。详见下文「用户 IP 归属」。
  - **纯 IP 目标的归属标注**：访问目标是 IP 而不是域名时，在它旁边标出归属地和所属网络；能识别出的云厂商、CDN 和平台（阿里云、腾讯云、华为云、Google、AWS 等）以醒目标签显示。所属网络按 IP 所在的自治系统（ASN）识别，对云厂商和 CDN 很可靠；不是知名网络时显示登记的机构名，鼠标悬停可看到 AS 号。两份数据都内置在程序里，离线查询。
  - **IP / 节点分析**：排查某一出口/入口 IP 或节点的流量异动与关联 UID。
  - **全局智能识别搜索**：顶栏输入框自动识别数字为 UID、IPv4/IPv6 为 IP、域名为 Host，一键直达对应视图。
  - **访问日志 Data Explorer**：多条件自由组合筛选（AND），分页（50/100/200/500），单条日志抽屉展示 UTC 与 UTC+8 对比，一键复制字段。
  - **流式 CSV 导出**：基于 ClickHouse 游标的 HTTP Chunked 边查边写流式导出，支持上限 100,000 条，内存占用极低。
- **动态数据库配置与 HTTP 协议 (8123 端口)**：
  - 原生支持通过 8123 端口使用 `http_port` 方式连接 ClickHouse。
  - 支持在 Web 面板「系统设置」中**随时动态修改、即时测试并热重载**连接地址，无需重启后台服务。
- **严格时区安全处理（杜绝 8 小时时间偏移）**：
  - 数据库内部继续保持原始 UTC+0 时间，不篡改任何历史数据。
  - 前端界面所有时间输入与展示统一为 **Asia/Shanghai (UTC+8)**，明确标明时区。
  - 后端自动将用户的本地时间范围精准转换为 UTC 查询条件：`WHERE time >= ? AND time <= ?`。
- **企业级安全性**：
  - 管理员账号密码登录，密码采用 Bcrypt 加盐哈希，禁止明文。
  - 5 次登录失败触发 IP 自动锁定的防爆破机制。来源 IP 只在请求来自可信反向代理（默认仅本机）时才采信 `X-Forwarded-For`，客户端无法靠伪造该请求头绕过锁定或伪造审计记录。
  - 自动记录管理员查询审计日志（记录谁在何时查询了哪个 UID、Host、IP 或导出了日志）。
- **AI 接入 (MCP)**：
  - 内置 MCP 接口（`/mcp`，Streamable HTTP），让支持 MCP 的 AI 助手直接查询访问日志，详见下文「AI 接入」。
  - 全部工具只读，使用独立的访问令牌，默认关闭，每次调用记入审计日志。
- **现代化 UI**：
  - 基于 React + TypeScript + Vite + Ant Design 5 + ECharts。
  - 完美支持 **深色模式 (Dark)** 与 **浅色模式 (Light)** 一键无缝切换。

---

## 🏗️ 架构设计

```mermaid
flowchart TB
    subgraph Browser["前端层 (React 18 + TS + Vite + AntD 5 + ECharts)"]
        UI_Dash["仪表盘 Dashboard"]
        UI_Host["Host 排行与画像"]
        UI_User["UID 深度画像"]
        UI_Domain["域名反查 UID"]
        UI_UserIP["用户 IP 归属 (跨省标记)"]
        UI_Explorer["访问记录 Data Explorer (流式 CSV)"]
        UI_Global["Header (全局搜索 + UTC+8 时区选择器)"]
        UI_Settings["系统设置 (ClickHouse 连接 / 管理员账号 / AI 接入)"]
    end

    AI["AI 客户端 (支持 MCP)"]

    subgraph Backend["后端服务层 (Go + Gin)"]
        MW["中间件 (JWT 鉴权 / 防爆破 / 审计 / CORS)"]
        TZ["时区引擎 (UTC+8 <-> UTC 精准映射)"]
        CK_Mgr["ClickHouseManager (HTTP 8123 / Native 动态连接池与热重载)"]
        Repo["参数化 SQL 构建器 (时间范围过滤 / 只取所需列)"]
        Export["CSV Streamer (Chunked 流式传输)"]
        MCP["MCP 接口 /mcp (只读工具 / 独立令牌)"]
        Geo["IP 归属查询 (ip2region 离线库)"]
        Audit["审计日志 (data/audit.jsonl)"]
    end

    subgraph ClickHouse["数据存储层"]
        Table[("default.access_log")]
    end

    Browser -->|HTTP REST API + JWT| MW
    AI -->|Streamable HTTP + 访问令牌| MCP
    MW --> TZ
    MCP --> TZ
    TZ --> Repo
    Repo --> CK_Mgr
    Repo --> Geo
    Export --> CK_Mgr
    MW --> Audit
    MCP --> Audit
    CK_Mgr -->|HTTP 协议 / 8123 端口| Table
```

---

## 🐳 Docker 部署 (备选方式)

如果您习惯使用 Docker 部署：

```bash
git clone https://github.com/rosalgee4-lgtm/across_log-panel.git
cd across_log-panel

# 首次启动：复制示例并填写自己的 ADMIN_USER、ADMIN_PASSWORD
cp .env.example .env
${EDITOR:-nano} .env

# 构建并启动容器
docker-compose -f deploy/docker-compose.yml up -d
```
访问：`http://服务器IP:8080`

---

## ⚙️ 配置文件说明

配置文件位于 `/opt/across_log-panel/.env`：

```env
# 服务监听端口
PORT=8080

# JWT 密钥（留空自动生成并持久化）
JWT_SECRET=

# 管理员账号与初始密码
ADMIN_USER=
ADMIN_PASSWORD=

# 可信反向代理：只有这些地址发来的 X-Forwarded-For 才会被采信（逗号分隔，可写网段）。
# 留空 = 只信任本机上的反向代理；none = 不信任任何代理
TRUSTED_PROXIES=

# ClickHouse 数据库连接 (通过 8123 端口 HTTP 协议连接)
CLICKHOUSE_PROTOCOL=http
CLICKHOUSE_HOST=127.0.0.1
CLICKHOUSE_PORT=8123
CLICKHOUSE_DATABASE=default
CLICKHOUSE_USERNAME=default
CLICKHOUSE_PASSWORD=
CLICKHOUSE_SECURE=false

# 界面展示时区（目前固定为 Asia/Shanghai，此项尚未生效）
APP_TIMEZONE=Asia/Shanghai
```

> **账号设置**：一键安装通过终端交互设置账号。手动或 Docker 部署首次启动时填写 `ADMIN_USER` 和 `ADMIN_PASSWORD`；初始化后只持久化密码哈希，可删除 `.env` 中的 `ADMIN_PASSWORD`。后台修改账号会立即使所有旧登录失效，重启后仍使用已保存的新账号。`data/config.json` 含私有配置，请勿上传或公开。

> **提示**：除了直接编辑 `.env` 文件，您可以在登录 Web 面板后，在 **「系统设置」** 界面直接进行可视化修改并一键测试连通性，保存后即刻热生效。

> **反向代理**：面板按“与 ClickHouse、反向代理装在同一台机器”设计，默认只采信本机反向代理传来的客户端 IP。如果 nginx、负载均衡或 CDN 回源节点在别的机器上，请把它们的地址写进 `TRUSTED_PROXIES`，否则登录锁定和审计日志里记录的会是代理的 IP。公网访问请通过 HTTPS 反向代理。

> **数据库密码**：设置页里密码留空表示沿用已保存的密码，但仅限主机、端口、用户名和协议都没变的情况；改了其中任何一项（或关闭 TLS）都需要重新输入，已保存的密码不会被发往新的地址。

### 数据目录

运行时数据都在 `/opt/across_log-panel/data/`，卸载面板时会保留：

| 文件 | 内容 |
| --- | --- |
| `config.json` | 管理员用户名与密码哈希、登录签名密钥、ClickHouse 连接（含数据库密码）、AI 接入开关与访问令牌哈希。保存后的内容优先于 `.env` |
| `audit.jsonl` | 查询审计日志，面板里展示最近 2000 条。清空操作本身会留下一条记录 |
| `ip2region_v6.xdb` | 可选，IPv6 归属地库 |
| `ip2region_v4.xdb` | 可选，用来替换内置的 IPv4 归属地库 |
| `ip2asn-combined.tsv.gz` | 可选，用来替换内置的所属网络（ASN）数据 |
| `dbip-city-lite.mmdb` / `GeoLite2-City.mmdb` | 可选，用于省份交叉比对的第二个归属地库 |

`data` 目录及其中的配置和审计日志只有运行面板的用户可读。

---

## 🗺️ 用户 IP 归属

左侧菜单 **「用户 IP 归属」** 按时间范围列出每个 UID 用过的客户端 IP 及其归属地，展开一行可看到该用户每个 IP 的省市、运营商、请求数和首末次出现时间。

### 跨省的判定

- 用户的 IP 归属到 **两个及以上境内省级行政区** 时，在 UID 前标记「跨省」。
- 只统计境内：境外 IP 和港澳台 IP 只在 IP 明细里展示，不计入省份，不会造成跨省。内网 / 保留地址、归属地库里查不到的地址同样如此。
- 归属地是 IP 的注册位置。手机流量和运营商 NAT 的出口 IP 可能不在用户实际所在的省份，页面上每个省份都给出了 IP 数和请求占比，可据此判断是偶发还是常态。

### IP 归属地库

使用 [ip2region](https://github.com/lionsoul2014/ip2region)（Apache-2.0 / MIT 双许可）的离线库，查询全部在本机完成，客户端 IP 不会发往任何外部服务。

- **IPv4 库已内置** 在二进制中，无需任何配置。
- **IPv6 库（约 37 MB）是可选的**：未加载时 IPv6 地址显示为「未知」且不参与跨省判定，页面会提示有多少个地址受影响。启用方法是把库文件放进面板的 `data` 目录后重启：

```bash
curl -fL -o /opt/across_log-panel/data/ip2region_v6.xdb https://raw.githubusercontent.com/lionsoul2014/ip2region/master/data/ip2region_v6.xdb
access-log restart
```

- **更新库**：把新版 `ip2region_v4.xdb` / `ip2region_v6.xdb` 放进 `data` 目录即可，目录里的文件优先于内置的那份。

### 省份交叉比对（可选的第二个库）

只靠一个库无法知道某个 IP 的省份可不可信。加载第二个独立的归属地库后，面板会逐个 IP 比对两库给出的省份：

- **两库一致**：IP 明细里标绿色对勾，可信度高。
- **两库不一致**：标出“另一库：某省”，该 IP 的归属存疑。
- **第二库无结论**：标灰色问号。DB-IP 对定位不了的国内 IP 一律回答北京，所以“第二库说北京、主库说别的省”按无结论处理，不算冲突。
- **用户层面**：只统计两库一致的 IP 时仍然跨两个及以上省份的用户，标为「跨省」；仅按主库判断跨省、未获确认的，标为「跨省 · 待确认」。筛选项里可以只看两库确认的跨省用户。页面顶部给出两库省份一致率。

启用方法（下载两个可选库：IPv6 归属地库和 DB-IP City Lite，共约 100 MB，解压后约 165 MB）：

```bash
access-log ipdb
```

重复运行即可更新到当月版本。支持的第二库是任何 MaxMind `.mmdb` 格式的城市库，按以下顺序在 `data` 目录查找：

| 文件 | 说明 |
| --- | --- |
| `GeoLite2-City.mmdb` | MaxMind GeoLite2，需要自行注册 MaxMind 账号下载，放进目录即可，优先使用 |
| `dbip-city-lite.mmdb` | [DB-IP City Lite](https://db-ip.com/db/download/ip-to-city-lite)，免费下载，`access-log ipdb` 下载的就是它 |

需要了解的限制：

- **主库仍是 ip2region**，第二库只用来确认或质疑，不会改变显示的归属地。
- **DB-IP 的省份精度不如 ip2region**。用 30 个省份已知的运营商 DNS 地址测试，ip2region 全对，DB-IP 对 28 个；两万个随机国内 IPv4 上两库一致率约 81%。所以“不一致”多数时候是 DB-IP 的偏差，“一致”才是有分量的信号。
- 未加载第二库时一切照旧，跨省只按 ip2region 判断，没有「待确认」这一档。

### 所属网络（ASN）数据

“这个 IP 是谁的”用的是另一份数据：[iptoasn.com](https://iptoasn.com/) 的 IP 到自治系统对照表（公有领域），同时覆盖 IPv4 和 IPv6，已内置在二进制中。

- 阿里云、腾讯云、华为云、AWS、Google、Cloudflare 等各自使用固定的 AS 号，按 AS 号识别比按名称可靠；电信、联通、移动等接入网络同样会标出，但不算作云厂商。
- 归属地和所属网络来自两份独立的数据，可能出现“所属网络已知、归属地未知”的情况（例如未加载 IPv6 归属地库时的 IPv6 地址）。
- Cloudflare、Google 这类使用任播的网络，同一个 IP 在全球多地同时应答，显示的归属地只是登记位置，参考意义不大。
- **更新**：从 iptoasn.com 下载新的 `ip2asn-combined.tsv.gz` 放进 `data` 目录后重启，目录里的文件优先于内置的那份。

单个时间范围最多统计 100 万个「UID + IP」组合，超出时页面会提示缩短时间范围；同一时间范围的结果缓存 60 秒，翻页、排序、筛选不会重复扫描 ClickHouse。

---

## 🤖 AI 接入 (MCP)

面板内置一个 MCP 接口，地址为 `http(s)://<面板地址>/mcp`，和面板共用同一个端口，无需额外进程。

### 开启步骤

1. 登录面板，进入「系统设置 → AI 接入 (MCP)」；
2. 点击「生成访问令牌」。令牌只显示一次，面板只保存它的 SHA-256 哈希；
3. 打开「启用状态」开关；
4. 把页面上给出的配置复制到 AI 客户端。以 Claude Code 为例：

```bash
claude mcp add --transport http access-log https://<面板地址>/mcp --header "Authorization: Bearer <访问令牌>"
```

### 可用工具

| 工具 | 用途 |
| --- | --- |
| `traffic_overview` | 总体指标（请求数、UID 数、IP 数、域名数、节点数）与请求趋势 |
| `top_hosts` | 域名排行，可限定节点或 UID |
| `host_profile` | 单个域名的指标与访问它最多的 UID |
| `user_profile` | 单个 UID 的指标与访问最多的域名 |
| `ip_profile` | 单个客户端 IP 的指标、关联 UID 与访问最多的域名 |
| `domain_lookup` | 域名反查 UID，支持子域名级联 / 精确 / 包含 |
| `query_logs` | 按条件筛选原始日志明细，每页最多 200 条 |
| `top_nodes` | 节点排行 |
| `node_profile` | 单个节点的指标 |
| `user_ip_locations` | 用户用过的 IP 及归属地（省、市、运营商），标出跨省用户；可只看跨省、按省份筛选或查单个 UID |

所有工具都接受 `preset`（`1h` / `6h` / `24h` / `today` / `yesterday` / `3d` / `7d` / `30d`）或 `start_time` + `end_time`，时间按 UTC+8 解释，默认最近 24 小时。

### 安全说明

- **默认关闭**：未启用时 `/mcp` 返回 404。
- **独立令牌**：访问令牌与管理员登录互不相通，管理员的登录 Token 不能用于 `/mcp`，访问令牌也不能登录面板。修改管理员密码不会使访问令牌失效，需要时请在设置页重新生成或吊销。
- **只读且有上限**：没有任何写入或导出类工具，列表类结果最多 100 条，日志明细每页最多 200 条，用户 IP 归属每页最多 50 个用户、每个用户最多列出 100 个 IP。
- **全程审计**：每次工具调用都会写入「查询审计日志」，用户名为 `mcp`。
- **数据去向**：启用后，AI 客户端查询到的访问日志会发送给它所使用的模型服务商，请在启用前自行评估。公网部署时请通过 HTTPS 反向代理访问，避免令牌明文传输。

---

## 📊 典型分析场景使用流程

### 场景一：域名反向追查访问者
1. 首页 **Host 访问排行榜** 中发现异常域名（例如 `api.openai.com` 请求突增）；
2. 点击域名进入 **Host 画像详情页**，查看总 PV、涉及独立 UID 数及具体服务节点；
3. 在下方 **“访问此域名的 UID 列表”** 中，查看访问量最大的 Top UID 及其客户端 IP；
4. 点击该 UID 直接下钻至 **用户画像页**，查看其完整的网络行为记录。

### 场景二：特定用户 UID 行为排查
1. 顶栏全局搜索框直接输入 `16728`，系统自动识别为 UID 并回车跳转；
2. 查看该用户访问最多的 Top 20 Host，快速判定其主要访问业务或异常外联；
3. 查看该用户完整的时间倒序流水，点击任一行展开抽屉对比 UTC 与 UTC+8 时间戳。

### 场景三：异常 IP 或节点流量溯源
1. 在 **IP 行为分析** 输入某一客户端 IP；
2. 聚合查看该 IP 归属的全部 UID 以及发往的 Host 域名；
3. 在 **节点分析** 中查看各代理节点的吞吐量分布，发现单节点过载风险。

### 场景四：排查跨省使用的账号
1. 打开 **用户 IP 归属**，选择时间范围（例如最近 7 天），打开「只看跨省用户」；
2. 列表按省份数从多到少排列，UID 前带「跨省」标记，鼠标悬停可看到具体是哪几个省；
3. 展开某个用户，对比各 IP 的归属地、运营商、请求占比和首末次出现时间：只有零星请求的外省 IP 多半是手机流量的归属偏差，多个省份长期并行使用则更像是账号共享；
4. 点击 UID 或 IP 继续下钻到 **用户画像** 或 **IP 行为分析**。

### 场景五：让 AI 助手代查
1. 在「系统设置 → AI 接入 (MCP)」生成令牌并开启，把配置加到 AI 客户端；
2. 直接用自然语言提问，例如“最近 24 小时访问 `api.openai.com` 最多的 10 个 UID 是谁”“UID 16728 昨天都访问了什么”“最近 7 天有哪些用户跨省使用，分别在哪些省”；
3. AI 的每次查询都会出现在 **查询审计日志** 里，用户名为 `mcp`。

---

## 📈 性能与规模演进说明

- **查询方式**：所有统计都直接对原始表 `default.access_log` 执行参数化聚合查询，每条查询都带时间范围条件（`WHERE time >= ? AND time <= ?`）并且只读取需要的列。建表时把 `time` 放在排序键最前（见 `migrations/clickhouse/001_initial_schema.sql`），时间范围过滤才能命中主键索引。
- **内存占用**：Host 排行先只按请求数选出前 N 个域名，再只对这 N 个域名统计去重的 UID 数和 IP 数，内存占用与域名总数基本无关（60 万个域名、800 万行的测试数据上约 150 MB）。此前的写法会给每个域名各建两个精确去重集合，域名多时会超出 ClickHouse 的单查询内存上限（`MEMORY_LIMIT_EXCEEDED`）。仪表盘上的“域名数”改为近似计数，误差在 1% 以内。
- **响应时间** 取决于数据量和所选时间范围。数据量大时，优先缩短时间范围。
- **预聚合加速（可选）**：时间范围很长、原始查询太慢或超时的时候，可以在设置页开启按小时的预聚合，见下文「预聚合加速」。
- **用户 IP 归属** 需要把时间范围内全部「UID + IP」组合取回后端再做归属识别，单次最多 100 万个组合，结果缓存 60 秒。

### 预聚合加速

总览、趋势、Host 排行和节点排行这四类查询，时间范围越长扫描的原始日志越多。在「系统设置 → 预聚合加速」开启后，面板会把访问日志按小时汇总成两张小表，这四类查询就不必再扫描全部原始日志。**默认关闭。**

工作方式：

- **谁来汇总**：面板自己。每个整点小时结束 10 分钟后，面板对这一个小时的原始日志做一次汇总，写入 `default.access_log_rollup_host`（每小时每个域名一行）和 `default.access_log_rollup_node`（每小时每个节点一行），并在 `default.access_log_rollup_state` 里记下这个小时已完成。首次开启会从最近的小时往前回填到所选的天数。
- **查询怎么用**：整点小时读汇总表；时间范围两头不足一小时的部分，以及最近还没汇总的小时，读原始日志；两部分合并。
- **哪些数字精确、哪些是估算**：请求数是直接求和，精确；按请求数的排行、趋势的分桶、最后访问时间也都与原始查询一致。UID 数和 IP 数用固定大小的去重估算结构（HyperLogLog）保存，是估算值：总览、趋势、节点排行的误差实测在 1% 以内，Host 排行通常约 1%、最大约 4%。没有保存精确的去重集合，是因为那等于把每小时出现过的 UID 和 IP 原样再存一遍，汇总表会和原始日志一样大。
- **不用物化视图**：物化视图会在每次写入 `access_log` 时执行，一旦它出错，日志写入也会跟着失败。这里唯一的写入方是面板，原始表和日志写入完全不受影响。（`migrations/clickhouse/002_mv_hourly_stats.sql` 是早期的物化视图方案，面板不使用它。）
- **随时可退**：关闭开关后所有查询立即回到原始日志；「删除预聚合表」会把三张表删掉，原始日志不动。汇总表不可用或查询出错时，页面也会自动退回原始查询。

需要了解的：

- **权限**：数据库账号需要能在 `default` 库建表、写入和执行 `ALTER ... DELETE`（仅在清理中断的汇总时用到）。
- **哪些查询不走汇总**：按节点或 UID 筛选的 Host 排行、5 分钟和 15 分钟粒度的趋势、所有针对单个域名 / UID / IP 的页面、日志明细、用户 IP 归属，仍然查原始日志。
- **迟到的日志**：一个小时在结束 10 分钟后汇总一次，之后才写入的、时间戳属于该小时的日志不会进入汇总表。
- **原始日志过期**：如果原始表设了 TTL，汇总表里更早的小时仍会保留；删除并重建预聚合表即可对齐。
- **占用空间**：估算结构大小固定，节点表每行最多约 100 KB，域名表里访问量大的域名每行最多约 25 KB，长尾域名每行只有几十字节。实际占用取决于节点数、热门域名数和回填天数，设置页会显示当前大小。
- **时区**：ClickHouse 服务器时区的偏移需要是整小时（绝大多数时区都是），否则汇总表不会被用于查询。
- **回填的开销**：回填按小时逐个进行，每个小时是一条针对该小时原始日志的聚合语句；单个小时内域名特别多、放不进查询内存上限时会自动分片。回填期间会持续占用一部分数据库资源。

---

## 📄 开源许可证

MIT License.

内置的 IP 归属地库来自 [ip2region](https://github.com/lionsoul2014/ip2region)，按 Apache-2.0 / MIT 双许可分发；所属网络（ASN）数据来自 [iptoasn.com](https://iptoasn.com/)，属于公有领域。可选的省份交叉比对库 DB-IP City Lite 不随本仓库分发，由 `access-log ipdb` 从 db-ip.com 下载，按 CC BY 4.0 许可使用（[IP Geolocation by DB-IP](https://db-ip.com)）。
