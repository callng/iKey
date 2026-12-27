# iKey

面向多款软件的在线授权平台。Go 服务内嵌 Vue 管理后台、PostgreSQL 迁移脚本和 OpenAPI 文件。管理员和各级代理使用同一个登录页，客户端通过 HTTPS 调用独立的授权 API。

## 使用本机实例

当前 Windows 工作区已配置独立的本机环境。在项目根目录用 PowerShell 运行 `.\.local\start.ps1`，访问 [iKey 控制台](http://127.0.0.1:8080)。管理员账号为 `admin`，初始密码保存在 `.local\admin-password.txt`。点击右上角账号可修改密码，修改后以新密码为准。`.\.local\stop.ps1` 同时停止本机服务和数据库。重启电脑后再次运行启动脚本。

脚本使用 `dist\ikey.exe` 和 `.local\config.yaml`。PostgreSQL 17 位于 `.local\pgsql`，数据目录为 `.local\data`，仅监听 `127.0.0.1:56343`。本机实例使用独立数据库 `ikey` 和进程内限流。构建 Windows 版本前先停止本机实例，完成后再启动。`.local` 和 `dist` 都保存在本机，Git 忽略这两个目录。

## 在新环境运行服务

准备 PostgreSQL 数据库和具有该库建表权限的专用角色。本机验证使用 PostgreSQL 17.5。以下命令在项目根目录执行，按 Windows x64 的构建产物举例。Linux 使用对应的 `ikey` 文件。拷贝到 Linux 后可运行 `chmod +x ikey ikey-client` 设置执行权限。

1. 运行 `.\dist\ikey.exe init`，生成带随机交付密钥的 `config.yaml`。已有配置可以直接使用。
2. 在配置里填写 `database_url`，例如 `postgres://ikey@127.0.0.1:5432/ikey?sslmode=disable`。可用 PostgreSQL 密码文件提供连接凭据。远程数据库按实际情况配置 TLS。
3. 运行 `.\dist\ikey.exe migrate`。升级前先备份数据库和交付密钥，迁移有版本记录和并发锁。
4. 运行 `.\dist\ikey.exe admin admin`，在隐藏输入提示里设置密码。此命令创建一个新管理员。服务也支持从标准输入读入单行密码。
5. 运行 `.\dist\ikey.exe serve`，打开 [管理后台](http://127.0.0.1:8080)。服务启动时自动应用待执行的迁移。[健康状态](http://127.0.0.1:8080/health) 同时检查数据库连接。

| 配置项 | 说明 |
| --- | --- |
| `listen` | 默认 `127.0.0.1:8080`，通过 `IKEY_LISTEN` 覆盖 |
| `database_url` | PostgreSQL 连接字符串，支持 `IKEY_DATABASE_URL` 和 pgx 连接池参数。迁移至少需要两个数据库连接 |
| `delivery_key` | 初始化时生成的 32 字节随机密钥，以 Base64 保存。所有副本及恢复实例使用同一个密钥。可通过 `IKEY_DELIVERY_KEY` 提供 |
| `redis_url` | 留空时本机限流。设置 `IKEY_REDIS_URL` 或此字段可用 Redis 7+ 共享登录、注册、卡密查询和代理卡充值的限流计数。连接超时时使用本机配额 |
| `tls_cert`、`tls_key` | 直接提供 HTTPS 时配置证书链和私钥文件路径，服务自动启用安全 Cookie |
| `secure_cookie`、`trusted_proxies` | 由网关终止 HTTPS 时启用 `secure_cookie`，仅向该网关开放后端监听端口。在 `trusted_proxies` 列表填入实际代理的 IP 或 CIDR，供 IP 限制和审计使用 |

配置文件默认位于工作目录，通过 `IKEY_CONFIG` 指定其他路径。配置和数据库备份包含敏感信息，应放在只有部署账号可读的目录。

## 首次接入软件

在「应用管理」创建应用，填写应用编号 `desktop`，设置客户端版本、心跳间隔、设备上限和重复登录策略。应用编号在创建后固定。正常运营按功能到期时间放行，免费运营向通过身份和设备检查的用户授予启动许可，停止运营会结束该应用的会话。

调低并发上限时，挤下最早会话策略会保留最新的会话，拒绝新登录策略会保留最早的会话。开启或调低绑定上限时，系统按照绑定先后保留前几台设备的使用权，并结束未绑定及超限设备的会话。已有绑定记录保留至解绑，调高上限可以恢复其使用权。

在「用户授权」开通一个账号 `demo`，给它授予 `app.run` 30 天和 `report.export` 7 天。运行下面的示例，在提示中输入用户密码。

```powershell
.\dist\ikey-client.exe -app desktop -user demo -device PC-01 -feature report.export
```

示例会读取应用公告并在线登录，检查指定功能后持续发送心跳。打开「在线会话」让用户下线，或在「用户授权」的详情页撤销导出权限，示例在下一次明确拒绝或本地许可截止时退出。`Ctrl+C` 主动退出并释放会话。用 `-once` 单次验证，用 `-server` 指向自己的 HTTPS 服务，`-version` 指定客户端版本。使用登录单卡时省略 `-user`，按提示输入单卡卡密。

### 客户端协议

[接口定义](api/openapi.yaml) 会随程序发布在 `/openapi.yaml`。参考 [Go 客户端源码](cmd/client/main.go) 处理超时、心跳、退出和功能到期。路径前缀为 `/api/client/v1`，客户端传入的 `app_id` 是公开的应用编号。后台 API 使用内部数字 ID。

| 调用 | 说明 |
| --- | --- |
| `GET /apps/desktop/config` | 查询公告、版本、更新地址、试用和计费配置 |
| `POST /accounts` | 按应用策略注册，检查设备注册频率，发放赠时和点数 |
| `POST /sessions` | 账号密码或单卡登录。单卡首次成功登录起算 |
| `POST /sessions/current/heartbeat` | 重新验证用户、应用、设备、会话和到期时间，更新许可 |
| `GET /sessions/current/features/report.export` | 调用时检查单个功能的权限 |
| `GET /sessions/current/data`、`PUT /sessions/current/data` | 读取点数和自定义数据，写入最多 32 KiB 数据 |
| `POST /redemptions/preview` | 用 `app_id`、`version`、`device` 和 `code` 预览充值卡名称、尾号、发卡时间、功能时长、点数及使用状态。作废卡返回 `CARD_VOID` |
| `POST /redemptions` | 账号凭据和 `code` 兑换用户充值卡，支持到期续费 |
| `POST /point-debits` | 提交功能标识 `feature`，服务端按应用配置扣点 |
| `POST /accounts/trial`、`POST /accounts/unbind`、`POST /accounts/password` | 申请试用、自助解绑、修改密码。解绑和修改密码会结束已有会话 |
| `DELETE /sessions/current` | 退出 |

账号登录请求使用 `Content-Type: application/json`。

```json
{
  "app_id": "desktop",
  "username": "demo",
  "password": "<用户输入的密码>",
  "device": "PC-01",
  "version": "1.0.0"
}
```

使用单卡时以 `card` 字段代替账号和密码。成功响应包含 `token`、`server_time`、`valid_until`、`heartbeat`、`points` 和按功能列出的 `features`。后续会话请求在 `Authorization` 中使用 `Bearer <token>`。时间为 RFC 3339，授权时长和心跳间隔使用秒。

每次启动重新获取在线许可。使用请求发出时的本机单调时钟，加上服务器返回的剩余许可时间。单个功能的截止时间取会话、`app.run` 及该功能到期时间中最早的一项。收到 `SESSION_REVOKED`、`APP_DISABLED`、`LICENSE_EXPIRED`、`FEATURE_DENIED` 等明确拒绝时立即停止对应操作。默认心跳间隔 60 秒，最长许可 180 秒。连接中断时仅在已获许可内重试。服务端提供的受保护功能需在执行时自行验权。

核销、扣点、解绑以及后台资金和订单操作使用 `Idempotency-Key` 请求头，同一笔重试复用同一个编号和参数，下一笔生成新编号。推荐 UUID。响应头 `X-Request-ID` 用于查找审计记录。后台通过 HttpOnly Cookie 登录，写请求附带登录或 `/me` 返回的 `X-CSRF-Token`。

## 发卡与代理

- 在「卡类配置」创建用户充值卡、登录单卡或代理充值卡。用户充值卡按 `max(当前时间, 原到期时间) + 购买时长` 续费，同一张卡只核销一次。单卡作为独立用户登录。代理充值卡用于代理钱包入账。
- 在「代理管理」开通一级代理，选择授权应用、操作权限和可见数据范围。一级代理可在授权范围内开设直属二级代理。点击树节点查看下级、设置、批次与流水。上下级关系在开户时确定。管理员可通过「代理公告」发布通知，代理登录或刷新后可在首页查看。
- 默认预付、等额划拨。管理员可为一级代理设置开户扣款、平台赠金、划拨扣费比例和下级默认费率。折价划拨的差额单独记为平台补贴。提卡费用按卡类独立进价优先，其次按标价乘费率。金额采用整数分，百分比采用基点，单价四舍五入到分后乘张数。
- 进价差额结算默认关闭。启用后，下级每张卡的进价与上级成本之差进入上级钱包。下级价格低于上级成本时需先调价。管理员直接发卡的提卡扣款为零。提卡扣款表示进货成本，终端零售收入按实际收款另行统计。
- 在「卡密管理」提卡，单笔最多 1,000 张。报价变化时需重新确认。卡密明文在加密交付文件中保存 24 小时，发卡人和管理员可在「提卡批次」重新下载。卡库与 CSV 中显示卡密尾号。未使用卡可作废，发卡人可按原权益补发。管理员可对整批未使用、未作废的付费订单冲正，按原单金额撤回差额和扣款。
- 账号首次使用代理发行的用户充值卡时确定服务归属。换代理续费时核销业绩计入该次发卡人，服务归属由管理员主动转交。冻结代理将暂停经营权限，已售授权单独管理。
- 「钱包流水」支持核对余额、流水、批次数量及核销状态。每天自动对账，结果写入 `reconciliation`。纠错追加反向流水，冲正时检查各方余额。
- 顶部的应用筛选写入页面地址，刷新、报表下钻和跨页勾选时沿用当前范围。钱包流水跨应用统计。
- 「批量任务」保存选中目标、进度和失败原因，可重试失败项目。导出完成后 7 天内可下载 CSV。执行任务和下载时都会重新检查操作员权限与数据范围。

## 备份与恢复

使用与数据库版本匹配的 PostgreSQL 工具。以下命令假设连接信息已经通过 PostgreSQL 环境变量或密码文件配置，数据库名为 `ikey`。

```sh
pg_dump --no-owner --no-privileges -Fc -f ikey.dump ikey
createdb ikey_restore
pg_restore --no-owner --no-privileges --exit-on-error --single-transaction -d ikey_restore ikey.dump
```

恢复时复制交付密钥，配置新数据库连接和独立监听端口，运行 `migrate` 和 `serve`。对比余额、卡密状态、用户权益和任务进度，再用「核对账目」、原批次下载和客户端登录验证。切换写入前暂停源实例，确保最终备份包含全部已提交交易。

## 从源码构建

使用 Go 1.25+、Node.js 22.12+ 和 npm。PowerShell 运行 `.\scripts\build.ps1`，Linux x64 交叉编译可加 `-Linux`。已安装前端依赖时可加 `-SkipInstall`。手动构建按以下顺序执行。

```sh
npm ci --prefix web
npm run build --prefix web
go build -tags=nomsgpack -trimpath -o dist/ikey ./cmd/ikey
go build -trimpath -o dist/ikey-client ./cmd/client
```

`npm run build` 生成 OpenAPI 类型，运行 TypeScript 检查并把前端构建到 `web/dist`。Go 构建时会嵌入这些资源。开发时可同时运行 `npm run dev --prefix web`，Vite 默认代理到本机 8080 端口。修改 `internal/store/queries.sql` 及迁移后运行 `sqlc generate`，生成代码已纳入源码。

在前端构建完成后运行 `go test ./...` 和 `go vet ./...`。设置 `IKEY_TEST_DATABASE_URL` 指向可创建 schema 的测试库，数据库集成测试会为每个场景新建并清理独立 schema。设置 `IKEY_TEST_REDIS_URL` 可额外验证跨实例限流。测试覆盖并发续费、代理隔离、交易重试、卡密交付、冲正、重启续跑、权限变化和断网到期。

业务设计与旧项目的功能对照见 [开发路线图](docs/roadmap.md)。
