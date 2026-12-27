# iKey

iKey 用来管软件的登录、授权和续费。用户可以用账号密码登录，也可以直接用卡密。你在网页后台给用户开权限、设到期时间，或者给代理设好进价，让他们自己提卡。

Linux 和 Windows 都能跑。Vue 3 后台已经打包进 Go 服务端，部署时只需要一个可执行文件和 PostgreSQL 14 或更高版本。Redis 可选。

## 编译

已经有 `ikey` 或 `ikey.exe` 的话，直接看[第一次启动](#第一次启动)。

从源码编译需要 Go 1.25+、Node.js 22.12+ 和 npm。在项目根目录执行。

**Linux**

```sh
npm ci --prefix web
npm run build --prefix web
mkdir -p dist
CGO_ENABLED=0 go build -tags=nomsgpack -trimpath -o dist/ikey ./cmd/ikey
CGO_ENABLED=0 go build -trimpath -o dist/ikey-client ./cmd/client
```

**Windows（PowerShell）**

```powershell
.\scripts\build.ps1
```

编译好的文件在 `dist` 目录里。`ikey` 是服务端，`ikey-client` 是用来试登录的示例程序。Windows 版带 `.exe` 后缀。

在 Windows 上也可以用 `.\scripts\build.ps1 -Linux` 编译 Linux x64 版，文件在 `dist/linux-amd64`。拷到 Linux 后，给要运行的文件加上执行权限，例如 `chmod +x ikey ikey-client`。

## 第一次启动

### 准备 PostgreSQL

如果已经有空库和能在里面建表的账号，跳过这一步。

用数据库管理员身份打开 `psql`。Ubuntu 上一般用 `sudo -u postgres psql`，Windows 上用 `psql -U postgres`。逐行执行下面的命令，第二行会提示你设置数据库密码。

```text
CREATE ROLE ikey LOGIN;
\password ikey
CREATE DATABASE ikey OWNER ikey;
\q
```

### 配置并启动服务

进入可执行文件所在目录。Linux 运行 `./ikey init`，Windows 运行 `.\ikey.exe init`。

打开刚生成的 `config.yaml`，改好 `database_url`。如果 PostgreSQL 就装在本机，可以直接用下面这行，填上刚才设置的密码。

```yaml
database_url: "host=127.0.0.1 port=5432 dbname=ikey user=ikey password='这里填数据库密码' sslmode=disable"
```

接下来创建后台管理员。命令里的第二个 `admin` 是账号名，可以自己改。密码按提示设置，程序会自动建表。

**Linux**

```sh
./ikey admin admin
./ikey serve
```

**Windows（PowerShell）**

```powershell
.\ikey.exe admin admin
.\ikey.exe serve
```

在本机打开 [http://127.0.0.1:8080](http://127.0.0.1:8080)，用刚创建的管理员账号登录。前台运行时按 `Ctrl+C` 停止 iKey。下次启动前，先确认 `database_url` 指向的 PostgreSQL 已在运行，再执行 `serve`。

如果服务跑在远程 Linux 服务器上，可以在自己电脑上执行 `ssh -L 18080:127.0.0.1:8080 用户名@服务器地址`。保持 SSH 连接，浏览器打开 [http://127.0.0.1:18080](http://127.0.0.1:18080)。

### Windows 本地启停

如果本机已配好 `.local\start.ps1` 和 `.local\stop.ps1`，在项目根目录运行 `.\.local\start.ps1`。脚本先启动本地 PostgreSQL，再用 `.local\config.yaml` 启动 `dist\ikey.exe`，等 `/health` 检查通过后输出后台地址。运行 `.\.local\stop.ps1` 会依次停止 iKey 和数据库。

## 发一张能直接登录的月卡

1. 到「应用管理」点「创建应用」，填名称和应用编号 `studio`，保留默认的「仅卡密登录」和「按时间」。
2. 创建成功后点「创建登录卡类」，填写卡类名称，选择「月卡」，点「保存并提卡」。
3. 确认提卡 1 张，点「复制卡密」。回到应用列表，点「调试登录」，把完整卡密粘贴到 `card`，发送请求。
4. 首次成功登录时激活，30 天从这时起算。下次用同一张卡登录可继续使用剩余权益。调试会实际激活这张卡。

也可以运行 `./ikey-client -app studio -device PC-01 -once`，按提示粘贴卡密。Windows 下使用 `.\ikey-client.exe`。

| 应用登录方式 | 用户怎么登录 | 可以发的卡 |
| --- | --- | --- |
| 仅卡密登录 | 输入登录卡密 | 登录卡 |
| 仅账号密码 | 输入账号和密码 | 账号充值卡 |
| 两种任选 | 任选一种凭据独立登录 | 登录卡、账号充值卡 |

切换登录方式前，后台会预览受影响的用户、会话、库存卡和卡类数量。确认后立即结束受影响的会话，暂停对应的登录、开户、充值和提卡，切回后恢复使用。原有权益和卡类设置保留，自然到期日照常计算。

## 给账号开 30 天，给导出功能开 7 天

在「应用管理」点「创建应用」，填好应用名称，编号填 `desktop`。登录方式选「两种任选」，计费选「按时间」，时间卡选「两种都支持」。创建成功后点「开通用户」，账号填 `demo`，设置密码。软件使用期限填 30 天，累计在线时长填 0。展开「高级授权 · 指定功能」，点「添加授权」，填 `report.export`，时长选 7 天。

另开一个终端，进入示例客户端所在目录。下面假设客户端和服务端在同一台电脑上。如果用了上面的 SSH 转发，在命令末尾加上 `-server http://127.0.0.1:18080`。

```sh
./ikey-client -app desktop -user demo -device PC-01 -feature report.export
```

Windows 下把 `./ikey-client` 换成 `.\ikey-client.exe`。按提示输入 `demo` 的密码。

看到「授权通过」后，在后台打开 `demo` 的详情，撤销 `report.export`。示例程序会在下次心跳时退出。去掉 `-feature report.export` 再跑一次，软件仍能启动。

只验证一次就加 `-once`。用卡密登录时，去掉 `-user demo`，按提示输入卡密。

## 发布新版和回退

在「应用管理」找到对应软件，点「发布新版」。填版本号、更新方式、外部下载地址和更新说明，点「预览发布」。核对客户端看到的内容和使用低版本的在线人数，再点「确认发布」。每个应用有一个正式发布渠道，安装包放在自己的官网或对象存储。

「版本历史」显示草稿、当前版本和历史版本。草稿可以继续编辑。点「回退到此版」并确认，就会恢复该版的更新方式、说明和下载地址。发布和回退都能在「审计日志」中查到。普通应用设置单独保存。

版本号按语义化版本比较，例如 `1.10.0` 高于 `1.9.0`。「提醒更新」允许旧版继续使用。「强制更新」会在登录和心跳时拦截低版本客户端。用 `-version 1.0.0` 可以试旧版客户端的更新提示。

## 计费和卡内权益

| 应用计费方式 | 启动软件 | 使用功能 |
| --- | --- | --- |
| 按时间 | 在自然有效期内或还有在线时长 | 可以给指定功能单独设置期限 |
| 按点数 | 零点也能登录 | 免费功能正常使用，收费功能按次扣点 |
| 时间＋点数 | 有可用时间才能启动 | 收费功能额外扣点 |

「卡类配置」里先选应用和使用方式。账号充值卡在核销时到账，登录卡在首次成功登录时激活。管理员可在「用户授权 → 详情 → 核销充值卡」输入完整卡密，核对账号和预计余额后确认。代理充值卡的面额进入代理钱包。

- **自然时间**连续计算。日卡为 24 小时，月卡为 30 天，季卡为 90 天，年卡为 365 天。续费从当前时间和原到期时间中较晚的一个起算。
- **在线时长**按账号累计。10 小时卡同时在两台设备用 1 小时后还剩 9 小时。最后一台设备主动退出就停止计时。异常断线最多计至上次许可截止，默认许可为 180 秒。免费运营期间暂停扣在线时长。
- **组合权益**可以同时包含自然时间、在线时长、点数和指定功能。先用自然时间，到期后自动切到在线时长。用户详情里可以核对时长和点数流水，人工调整时要填原因。

注册赠送、试用和解绑扣费跟随应用的计费方式。变更计费方式前，后台会列出现有用户、未用卡和受影响的卡类。保存后暂停与新规则冲突的卡类，重新配置并启用后可继续提卡。已发卡按提卡时保存的权益兑现。

从纯点数改为需要时间的模式时，已有的点数和之前售出的纯点数卡保留登录权益，直至这部分点数用完。改为按时间时，已售点数仍按切换前的功能价格消费。改为按点数时暂停在线计时。

### 试一次导出扣 2 点

把 `desktop` 设为「时间＋点数」。在「计费方式」里添加计费功能 `report.export`，每次 2 点。「另需功能授权」默认关闭，开启后还要给用户单独开通 `report.export`。给 `demo` 增加 100 点，运行下面的命令。

```sh
./ikey-client -app desktop -user demo -device PC-01 -feature report.export -debit export-order-001 -once
```

第一次扣 2 点，余额为 98 点。用同一业务编号重试会返回上次结果。下次导出换一个新编号。省略 `-debit` 可以只检查权限和价格。

## 代理怎么提卡

在「卡类配置」创建一张月卡，选好应用和「账号充值卡」，标价填 30 元，软件使用期限选 30 天。在「时间＋点数」应用里还可以填 100 点。到「代理管理」开通一级代理，选好应用，勾选「提卡与交付」，把提卡费率设为 80%，再给他充 100 元。

代理从同一个登录页进后台，在「卡密管理」点「提卡」。每张进价 24 元，提 4 张扣 96 元，余额还剩 4 元。如果给这个卡类单独设了进价，就按单独的价格算。

提卡时可以分别看到每张卡给用户的权益和本次从代理钱包扣的人民币金额。每次最多提 1,000 张。管理员和有交付权限的原提卡人可在卡密未使用期间复制完整卡密，也可在「提卡批次」下载该批次当前可交付的卡。卡密列表和 CSV 只显示尾号。卡密、批次、核销记录和导出都保留提卡时的权益快照。

给一级代理勾选「下级管理」和「下级划拨」，他就能开通二级代理并划拨余额。默认上级扣多少，下级就到账多少。开户费、赠金和进价差额在「下级代理政策」里设置。分润和冲正的计算见[代理与钱包](docs/roadmap.md#四卡密代理与钱包)。

## 卡密管理

在卡密尾号旁点复制图标可以取一张。要分发多张，先按应用、用途、卡类、状态或提卡时间筛选，在「更多筛选」选「尚未取出」，勾选后点「复制所选」。每行一张，复制和下载都会更新最近取出时间和操作人。浏览器限制剪贴板访问时，可在临时窗口全选复制。要查找多张卡，点「批量查卡」粘贴完整卡密。

「本页」只勾选当前页，翻页可继续勾选。点「全选筛选结果」后可逐张取消。批量操作会预览可处理数量、跳过原因及下线人数，提交后能在当前页面查看进度、失败原因和重试。补发成功后可直接查看补发批次。

- 冻结会阻止交付、激活、登录和核销，同时撤销已激活登录卡的在线会话。自然时间和功能期限继续计算，在线时长停止扣除。解冻后需重新登录，用户授权中的独立冻结仍然生效。
- 作废会永久停用原卡。原提卡人可对未使用且未冻结的卡选择「作废并补发」，新卡沿用原权益。
- 删除会永久停用有效卡，并将记录移到「已删除」。已核销的充值卡保留到账权益。作废和删除均保留原扣款，退款通过符合条件的整批冲正办理。
- 管理员可以单独授予代理「卡密冻结与解冻」「删除卡密」「作废已激活登录卡」。删除有效卡还需持有对应作废权限。已激活卡的操作同时受发行范围和当前用户归属限制。

## 接入自己的客户端

在控制台选好应用，点击侧栏底部的「客户端接口文档」，调试表单会带入应用编号。也可以直接打开服务的 `/docs` 页面。默认本机地址是 [http://127.0.0.1:8080/docs](http://127.0.0.1:8080/docs)。

在「读取应用配置」点「发送请求」，查看实际的 HTTP 状态、耗时、响应体和响应头。用客户端测试账号或卡密登录后，当前标签页会自动为心跳、验权和扣点带上令牌。调试请求直接发给当前服务，激活、核销和扣点会实际生效。

先请求 `GET /api/client/v1/apps/desktop/config?version=1.0.0`。`update_available` 为真时展示 `version`、`release_notes` 和 `update_url`。`force_update` 为真且有可用更新时提示用户升级。运行中收到 `UPGRADE_REQUIRED` 时，停用当前版本并重新获取配置。

客户端根据配置里的 `login_mode` 选择登录入口。`card` 使用卡密，`account` 使用账号密码，`both` 允许任选一种。每次启动都要联网登录。用 `POST /api/client/v1/sessions` 提交 JSON，`app_id` 填应用编号。

**卡密直接登录**

```json
{
  "app_id": "studio",
  "card": "<用户输入的登录卡密>",
  "device": "PC-01",
  "version": "1.0.0"
}
```

**账号密码登录**

```json
{
  "app_id": "desktop",
  "username": "demo",
  "password": "<用户输入的密码>",
  "device": "PC-01",
  "version": "1.0.0"
}
```

登录成功后，后续请求带上 `Authorization: Bearer <token>`。按 `heartbeat` 指定的间隔调用 `POST /api/client/v1/sessions/current/heartbeat` 更新权限，默认每 60 秒一次。正常退出时立即调用 `DELETE /api/client/v1/sessions/current`。

登录和心跳都返回更新信息和本次许可。`features` 记录各功能的有效截止时间，`features["app.run"]` 表示当前的启动授权。展示余额时读 `billing_mode`、`calendar_expires_at`、`online_seconds` 和 `points`。自然到期时间可以为空，剩余在线秒数向上取整。

断网时最多用到 `valid_until`。如果启动权限或当前功能更早到期，就按更早的时间停用。服务端明确拒绝时，立即停用对应功能。计时和重连的写法见 [Go 示例](cmd/client/main.go)。

以下路径相对于 `/api/client/v1`。

- `GET /sessions/current/features/report.export` 查询授权和每次的 `cost`。收费操作执行前调用 `POST /point-debits`，提交 `{"feature":"report.export"}`。服务端按应用价格扣点，成功后返回 `cost` 和 `points`。余额不足返回 `POINTS_INSUFFICIENT`，缺少独立授权返回 `FEATURE_DENIED`。
- `POST /redemptions/preview` 提交 `app_id`、`device`、`version` 和 `code`。`features`、`online_seconds` 和 `points` 是卡内权益。未用卡还返回预计自然到期时间、`remaining_online_seconds` 和 `points_after`。一起提交 `username` 和 `password` 可按已有余额估算，省略时按空账号估算。
- `POST /redemptions` 提交上述字段及账号密码，按响应里的 `calendar_expires_at`、`online_seconds` 和 `points` 显示实际余额。预览和核销响应中的 `release` 是当前版本信息。

充值、扣点、解绑和提卡都要带 `Idempotency-Key`。同一笔请求超时重试时，沿用原来的编号和参数。调试下一笔业务时点「换新编号」。需要导入其他工具时，可在文档页右上角下载 [OpenAPI 定义](api/openapi.yaml)。

后台发布接口以 `/api/console/v1/apps/{id}/releases` 为根路径，`id` 为应用的数字编号。`GET` 查看版本记录，`POST` 保存草稿，`PUT /{release_id}` 携带 `revision` 编辑草稿。`POST /preview` 预览后，将返回的 `current_id` 连同发布内容提交给 `POST /publish`。发布草稿还要带 `draft_id` 和 `revision`。回退时先用 `rollback_id` 预览，再将 `current_id` 提交给 `POST /{release_id}/rollback`。写入草稿、发布和回退都需要后台会话、CSRF 令牌及请求编号。

## 部署到服务器

默认只监听 `127.0.0.1:8080`。从其他电脑访问时，用 HTTPS，示例客户端加上 `-server https://你的域名`。

- 由 iKey 提供 HTTPS 时，在 `config.yaml` 里填好监听地址 `listen`、证书路径 `tls_cert` 和私钥路径 `tls_key`。
- 用同机的 Nginx 或 Caddy 处理 HTTPS 时，把请求转发到 `127.0.0.1:8080`，设置 `secure_cookie: true`，并把代理的实际 IP 填进 `trusted_proxies`。

iKey 默认从当前工作目录读取 `config.yaml`。用 systemd 启动时，可以用 `IKEY_CONFIG` 指定配置文件的绝对路径。监听地址、数据库、卡密交付密钥和 Redis 地址也可以用 `IKEY_LISTEN`、`IKEY_DATABASE_URL`、`IKEY_DELIVERY_KEY`、`IKEY_REDIS_URL` 覆盖。

单机运行时 `redis_url` 可以留空。多台服务共用一个数据库和同一份 `delivery_key`，需要共享限流计数时再接 Redis。

## 升级和备份

升级前备份数据库和 `config.yaml` 里的 `delivery_key`，停止旧版服务。新版 `migrate` 和 `serve` 会自动更新表结构，使用原密钥把仍有交付文件的旧批次按摘要匹配，再按张加密保存未使用卡。已清理交付文件的旧卡仍按原权益验证，完整卡密无法恢复，可由原提卡人作废补发。首次激活、核销、作废、删除和冲正时清除相应交付密文。

升级后的旧应用默认允许两种登录。旧版 API 创建应用时省略 `policy.login_mode` 采用 `both`，编辑时省略沿用原值。新版控制台创建应用默认选 `card`。

本次升级使用 PostgreSQL 14 引入的 `range_agg` 合并同一账号的在线区间。旧应用的版本配置会生成一条当前生效的记录，发布人显示为「历史配置」，用应用创建时间代填旧发布时间。旧应用初始采用「时间＋点数」和自然时间卡，原有功能扣点继续要求独立功能授权。旧批次里缺少的在线时长按 0 秒处理。

下面用 PostgreSQL 管理员账号把 `ikey` 备份成 `ikey.dump`，再恢复到新库 `ikey_restore`。这里假设数据库用户也叫 `ikey`。

```sh
pg_dump --no-owner --no-privileges -Fc -f ikey.dump ikey
createdb -O ikey ikey_restore
pg_restore --role=ikey --no-owner --no-privileges --exit-on-error --single-transaction -d ikey_restore ikey.dump
```

## 开发和测试

改前端时运行 `npm run dev --prefix web`，Vite 会把 API 请求转给本机 8080 端口的 Go 服务。改了数据库查询或表结构后运行 `sqlc generate`。

编译完前端再跑 `go test ./...` 和 `go vet ./...`。数据库集成测试用 `IKEY_TEST_DATABASE_URL` 指定允许创建 schema 的测试库，Redis 测试用 `IKEY_TEST_REDIS_URL`。
