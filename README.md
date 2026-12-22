# ProxyFlow

[English](docs/README.en.md)

ProxyFlow 是 Go 1.24+ 编写的上游代理池与 HTTP/SOCKS5 统一入口，提供 API_KEY 鉴权的 React 管理台。SQLite 是代理、来源、失效与移除记录、测活结果、任务和配置的持久化事实来源。纯 Go modernc.org/sqlite 支持 CGO_ENABLED=0。

管理台保留白橙玻璃界面、手机紧凑列表、数千条代理的 SQL 组合筛选与真实服务端分页、跨页多选、单条/全池/所选测活、地区筛选及完整 URL 导入导出。

## 新安装

应用只读取 **PROXY_DB 一个环境变量**，默认 data/proxyflow.db；也可使用 --db 参数。不自动加载 .env。端口、API_KEY、代理认证、连接池、超时/重试、日志、订阅与测活设置全部存入 SQLite。旧进程环境变量即使残留也不参与默认值、初始化或重启。

~~~bash
./proxyflow init
# 默认代理 8280、管理 8281。终端只显示私有引导密钥文件路径。
./proxyflow
~~~

init 是本地命令，无公开初始化接口。默认启用管理 API，必须使用非空持久 API_KEY。未在显式 JSON 中提供 apiKey 时生成随机密钥，写入 data/proxyflow.db.bootstrap-key-*（权限 0600）；在本机读取该文件，打开 http://127.0.0.1:8281 登录。设置页更换密钥后可删除引导文件。数据库已有设置时 init 拒绝覆盖。

使用自定义初始配置：复制 [settings.example.json](settings.example.json)，改需要的字段，再运行：

~~~bash
./proxyflow init --settings /private/initial.json
~~~

JSON 是一次性输入，之后修改文件不影响数据库。包含凭据时保存在私有位置。API 开关、false/0、空字符串与空订阅按字段规则持久化，不会在重启时被默认值覆盖。

## 设置与生效方式

在已鉴权的“设置”页或 GET/PUT /api/settings 管理配置。PUT 携带 revision 防并发覆盖；字段校验、保存及来源启停同事务提交，失败不改变运行状态。读取只返回 apiKeySet/authPasswordSet，省略密钥值。

| 分类 | 字段 | 生效 |
| --- | --- | --- |
| 监听 | proxyPort、apiEnabled、apiPort | 保存后重启；Docker 发布端口同步调整 |
| 管理鉴权 | newAPIKey（独立更换字段） | 提交后立即生效；当前页面更新 token、取消旧轮询 |
| 代理认证 | authUsername、newAuthPassword | 重启；省略新密码保持，显式空字符串清除 |
| 连接/转发 | maxIdleConns、maxIdleConnsPerHost、maxRetryCount、requestTimeoutSeconds | 重启 |
| 日志 | accessLog | 重启 |
| 订阅 | proxyURLs、proxyURLIntervalSeconds | 实时；周期 0 为启动/更改后获取一次；空列表停用全部 |
| 测活 | checkURL、checkRetry | 重启 |

入口认证用户名支持按出口国家选择代理。假设 `authUsername` 配置为 `admin`，密码保持不变时，HTTP 代理和 SOCKS5 客户端可以使用 `admin-us` 或 `admin-US` 登录，连接只会使用已测得出口国家为 US 的活动代理。直接使用 `admin` 仍轮询全池。国家后缀必须是两个英文字母，并按已保存的出口国家代码匹配；尚未测出地区或没有匹配结果时不会回退到其他国家。使用此功能前先执行代理测活以写入出口地区。

端口 1–65535，启用 API 时两端口不得相同。连接池 0–1000000，转发/测活重试 1–100，超时 1–3600 秒，订阅周期 0–86400 秒，URL 要求 HTTP(S)。API_KEY 为 1–4096 字节的可打印 ASCII，不得清空或含首尾空白；控制字符、DEL、非 ASCII 在保存前拒绝，避免保存无法通过浏览器和 HTTP 请求头传输的密钥。页面区分“已保存”和“等待重启”，重启后标记收敛。

API PUT 示例（settings 省略字段保持）：

~~~json
{"revision":1,"settings":{"accessLog":false,"maxIdleConns":0,"proxyURLs":[]},"newAuthPassword":""}
~~~

管理被禁用、密钥丢失或端口不可达时，停止服务后使用本地恢复命令：

~~~bash
./proxyflow configure --settings /private/recovery.json
~~~

recovery.json 可只含 apiEnabled/apiPort/apiKey 等需更新字段。该入口要求本地数据库权限，不开放网络恢复接口。随后重启。健康检查也读取数据库；保存新端口后及时重启，避免检查尚未应用的新端口。

## 从多文件版本升级到 2.0.0

1. 停止旧实例，备份配置、全部代理文件和失效文件，先在副本验证。不要用新安装模板清空升级输入。
2. 在旧运行目录或副本中显式执行以下命令。旧 .env 仅作为这次迁移数据读取，进程环境不参与。相对旧文件路径按当前目录解释，必要时改绝对路径。原文件不移动、不删除、不回写。

~~~bash
./proxyflow migrate-legacy --legacy-env /private/old.env --db /persistent/proxyflow.db
~~~

也可用 JSON 初始化，并明确列出原始文件：

~~~bash
./proxyflow init --settings /private/initial.json --files /backup/a.txt,/backup/b.txt --failures /backup/failure-proxy.txt --db /persistent/proxyflow.db
~~~

3. legacy-files-v1 同事务提交代理、全部来源关系、失效、原始失效行/行号和完成标记。文件 I/O、超长行、无法解析/歧义失效输入中止整批；修正输入后可重试。普通无效代理行计数并跳过。GET /api/status 的 migration 提供路径、SHA-256 与统计，不含代理凭据。
4. 迁移与设置初始化有独立标记：迁移失败不会锁死设置初始化；完成后重复执行不重导、不读后来改变的文件，清空池不重新播种。已初始化数据库的 migrate-legacy 只处理未完成迁移，绝不覆盖设置。显式旧 dotenv 中 PROXY_MIGRATE_LEGACY 的 false/0/no（不区分大小写）表示延后，随后显式传入 --files/--failures 可执行迁移。
5. 核查完整身份、失效、统计及重启恢复后再使用。后续代理和设置管理只操作数据库。删除旧环境注入；残留值也不会生效。

旧 .env 未写路径时，无订阅默认 proxy.txt，失效默认 failure-proxy.txt；它们作为显式升级输入缺失会报错。不存在的失效文件应在迁移用副本中显式填空，不要遗漏真实失效输入。

## 旧失效别名与远程来源

完整 url.URL.String() 为唯一身份，保留认证转义、缺省/空密码、IPv6、端口有无、path/query/fragment，同主机不同认证不合并。拨号补默认端口不改变身份。旧实现失效格式丢失 URL 组成部分，仅包含协议、解码认证和原始 URL.Host；本地迁移只在全批唯一时关联，歧义中止。

订阅先恢复数据库快照，再异步拉取并单来源事务替换。网络错误、非 2xx、空/无效/截断/超 10 MiB 响应保留旧快照。每个来源持久保存启停代次，抓取在开始时捕获代次、提交时核对；停用后再启用同一 URL 也会启动新代次的抓取，周期为 0 时仍会执行这次刷新，旧响应不能覆盖恢复后的快照。failed/deleted 不因导入/订阅复活。无变化、顺序变化或仍被其他来源持有时，不无故使检测 token 失效。

未从本地批次解出的旧失效原文、路径与行号持久保存。新候选命中有损别名时，整来源回滚并记录映射要求；当前只有一个到达的候选也不能证明跨来源唯一。通过鉴权接口处理：

- GET /api/legacy-failures：原文、行号与当前决定（含凭据，仅鉴权后返回）。
- POST /api/legacy-failures/resolve：id、bindings，每项为完整 url 和 disposition: failed/allowed。failed 持久剔除；allowed 只豁免这条别名约束，不自动恢复墓碑。

~~~json
{"id":1,"bindings":[{"url":"http://user@host.example:80/path","disposition":"failed"}]}
~~~

另一来源出现不同完整身份时仍需独立映射，不按 Host、部分认证或到达顺序猜测。管理导入同样受约束。补映射后等待下一刷新或更改订阅周期触发。

晚于导入或订阅执行失效迁移时，会同时核查数据库中已活动的完整身份；存在未决别名匹配则整批回滚，完成标记也不写入。请保留原始文件，在迁移副本中明确完整 URL 后重试。重新启用历史来源或显式恢复代理也会检查相同约束；未决时返回 409，设置、revision、密钥及路由均不部分改变。

从 schema 1 数据库升级时，旧版未保存原始失效行，无法从哈希恢复。若此前有失效记录，会保留原数据与完成标记、设置 `legacyAuditRequired` 并暂停路由，不自动重读原文件。POST `/api/legacy-failures/audit` 显式提交 file 和完整 content（匹配原 SHA-256），必要时附 decisions（line、bindings）解决歧义。审计事务可失败重试，未决的已存远程候选也阻止提交。

schema 3 的早期实现还可能已存入“未决旧失效别名 + 仍活动的完整代理 URL”。升级到 schema 4 时，应用会在发布首个路由快照前复核数据库内保留的失效原文；发现别名与活动完整 URL 冲突时暂停路由，保留全部记录和一次性迁移标记。此时使用鉴权 API `/api/legacy-failures` 查看证据，再对每个确切完整 URL 调用 `/api/legacy-failures/resolve` 提交 `failed` 或 `allowed` 决定；只有未决活动身份全部消除后才恢复路由。该恢复不重读、不覆盖旧代理/失效文件，也不需删除迁移标记。schema 1 的哈希审计流程仍按上段执行。当前数据库结构版本为 schema 4；启动会事务式升级较早版本。

## 管理接口

全部 /api 接口校验持久 API_KEY，query key 优先于 X-API-Key。控制台使用请求头，导出链接沿用 query key。JSON 为 success/message/data。

| 接口 | 用途 |
| --- | --- |
| GET /api/status | 池、数据库路径、迁移证据、分组、任务、审计要求 |
| GET /api/proxies、/api/geo | SQL 组合筛选分页 |
| POST /api/import | content、target、replace，数据库分组导入 |
| GET /api/export | source、state、format，完整 URL 导出 |
| POST /api/proxies/delete、/restore | proxies 数组，事务移除/显式恢复 |
| POST /api/test-proxy | 单条检测，保留失败代理 |
| POST /api/check-all/start、/api/check-selected/start | 全池/所选批测 |
| GET /api/check-all/status | 持久任务；终态保存故障返回 503，后续查询重试 |
| POST /api/geo/refresh | 清空地区并阻止迟到填回 |
| GET /api/get-proxy | 轮询，check=true 失败会持久剔除 |
| GET/PUT /api/settings | 设置读取/事务保存，不回传密钥 |

page/pageSize/q/type/status/country/source/state 可组合；默认 20 条、上限 100，SQL 先筛选/count 再 LIMIT/OFFSET。返回 total、poolTotal、count、page、pageSize、totalPages 与全池 counts/unknown。越界修正末页，空列表 []。q 为 Unicode 大小写归一的字面子串。来源筛选和导出一致：活动为首启用来源 owner，失效/移除为首历史 owner；仍保留全部来源关系。

导入默认 manual:default，替换仅改变目标分组成员，其他来源持有的代理保留；全无有效输入拒绝替换。重复 URL 仍可建立来源关系，剔除输入单独计数。管理检测保留失败代理，get-proxy?check=true 的结果/剔除同事务。真正变化或未检测项目计 skipped，不冒报 invalid。结果与进度原子保存，重启将 running 标 interrupted。

## Docker 与 Compose

先初始化，再启动，无需旧配置环境变量：

~~~bash
mkdir -p data
docker run --rm -v "$(pwd)/data:/app/data" ghcr.io/rfym21/proxy-flow:latest ./main init
# 本地读取 data/proxyflow.db.bootstrap-key-* 后，启动并登录管理页导入代理。
docker run -d --name proxy-flow -p 8280:8280 -p 127.0.0.1:8281:8281 -v "$(pwd)/data:/app/data" ghcr.io/rfym21/proxy-flow:latest
~~~

普通 Compose 使用同一 ./data，初始化后 docker compose up -d。新池为空时通过 http://127.0.0.1:8281 的“导入导出”添加第一批。升级先以单次容器执行 migrate-legacy，旧 .env 和原文件只读挂载、使用正确容器内路径；不要直接启动空新库覆盖旧迁移计划。

WARP 版共享 warp 网络命名空间，同样先用独立初始化容器写 ./data，再启动 WARP Compose。管理端口在 **warp 服务上环回发布 8281**，登录后可导入/恢复；proxy-flow 不单独发布端口。修改库中端口后同步更新 warp ports 并重启。

WARP 检查执行 ./main healthcheck --check-proxy，以只读连接获取库中 API 地址和密钥，再请求 check=true。首次导入前空池会 unhealthy，check=true 会持久剔除失败代理。普通 healthcheck 检查管理 API，API 禁用时探测数据库配置的代理端口。

## 存储、备份与回退

持久化整个 /app/data，含 DB/WAL/SHM；目录可写，每实例独占一份库。FULL 同步、外键、串行写和 commit 后发布快照保持一致，不支持多个进程共享库时自动同步各自内存池。

停止写入并正常关闭后复制整个目录，或用 SQLite backup API 在线备份；运行中不要只复制 .db。库含代理认证和管理密钥，备份应私有。原文件是历史备份，不是升级后最新状态。回退文件版前停新写入，鉴权导出活动和 state=failed 到新路径，保留数据库；不要删完成标记“重置”。

## 开发与验证

~~~bash
go test ./...
go test -race ./...
go vet ./...
bash scripts/build-with-web.sh ./proxyflow
GOTOOLCHAIN=go1.24.0 bash scripts/verify-sqlite-builds.sh
python3 scripts/verify-storage-smoke.py /absolute/path/proxyflow
python3 scripts/verify-settings-smoke.py /absolute/path/proxyflow
python3 scripts/verify-legacy-guards.py /absolute/path/proxyflow
python3 scripts/verify-sqlite-docker.py local-image:tag
~~~

smoke 加 --serve 保留隔离预览。NODE_PATH 指向项目外安装的 playwright-core 后可运行 verify-management-browser.cjs、verify-settings-browser.cjs 和 verify-management-races.cjs。验证只用临时数据和本地合成上游。

需要 Go 1.24+、Node 22+。发行含 Windows/386、Windows/amd64、macOS/Linux amd64/arm64。Windows 盘符 DSN 使用 file:///C:/...，字符支持受文件系统限制（Windows 不允许 ? 文件名）。Windows 可执行文件已在 Wine 下验证。
