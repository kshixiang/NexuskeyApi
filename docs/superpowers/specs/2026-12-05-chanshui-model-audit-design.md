# 渠道「掺水检测」接入设计（chanshui.dev）

日期：2026-12-05

## 意图与原因

现有 `channel-test` 只回答"渠道能不能用、延迟多少",不能回答"这个上游模型是否真的具备它宣称的能力"(指纹、注入防护、工具调用、联网、知识、推理、识图等)。`chanshui.dev` 提供了一套面向 Agent 的公共异步检测 API,正好补上这个空缺。

本次选择方案 1:**在渠道详情中提供管理员主动发起的模型质量检测**,不动 relay 链路、不改现有测试流程。另按后续要求,**普通用户在模型详情页按 `(分组, 模型)` 查看检测评分与历史**,不暴露具体渠道。

## 目标 / 非目标 / 反目标

**目标**

- 管理员在渠道列表对某个渠道 + 模型发起检测,可选检测板块。
- 检测是异步的:发起立即返回,轮询由前端完成;后端保存记录,不受上游 24 小时内存保留限制。
- 展示总分(`verdict.total`)与各板块明细;管理员按渠道查看历史,普通用户按 `(分组, 模型)` 查看评分与历史。
- 用户端只展示分组维度,不暴露渠道 ID/base_url/密钥/优先级/权重。
- **用户端检测报告仅登录用户可见**,未登录游客看不到入口也拿不到数据。
- 上游密钥绝不出现在响应、日志或数据库里。

**非目标**

- 不给普通用户发起检测的入口(会产生真实 token 消耗并受每 IP 60 秒限流);用户端只读。
- 不在 relay 层加透传路由。
- 不做定时任务自动巡检所有渠道(可作为第二阶段)。
- 不根据分数自动禁用渠道或改渠道状态。
- 不改现有 `controller/channel-test.go` 的行为。

**反目标(会让这个改动算失败)**

- 发起检测时阻塞 HTTP 请求数分钟。
- 把渠道的 `api_key` 记录到检测表或返回给前端。
- 未登录用户能通过任何路径读到检测评分或历史。
- 在 SQLite / MySQL / PostgreSQL 任一数据库上跑不起来。

## 约束

- 遵循 `AGENTS.md`:JSON 一律走 `common.*` 封装;三种数据库兼容;前端用 Bun;改动后默认只做语法/静态检查,不跑测试和构建。
- 不改动受保护的项目标识(new-api / QuantumNous)。
- chanshui.dev 限制:创建检测每 IP 每 60 秒 1 次;轮询不计数;结果内存留存 24 小时;状态 `queued/running/done/partial/cancelled`;板块枚举见下。
- 渠道密钥来源:本地实现 `firstEnabledKey(channel)`——遍历 `channel.GetKeys()`,按 `ChannelInfo.MultiKeyStatusList` 跳过禁用项,取第一个启用 key。不用 `GetKeys()[0]`(可能是禁用 key),也不用 `GetNextEnabledKey()`(polling 模式会改轮询索引,检测不该影响真实流量)。空 key/空 base_url 直接拒绝。
- 出站固定域名 `https://chanshui.dev`,不接受用户传入 URL,复用 `service.GetHttpClient()`(自带 SSRF 重定向防护)。

## 考虑过的方案

1. **渠道详情加"掺水检测"(本次采用)** — 独立 service/model/controller + 一个前端 dialog。改动边界清楚,不动 relay,易回退。代价:管理员需要手动发起。
2. **扩展"测试渠道"按钮** — 复用入口,但现有测试是同步的,检测要等几分钟轮询,会拖慢/破坏原测试体验。放弃。
3. **网关透传检测 API** — 让终端用户通过网关 token 调用。上游 key 必须放请求体透传,有泄露风险且限流按 IP 共享。放弃。
4. **定时巡检 + 告警** — 作为方案 1 之上的第二阶段更合适,不在本次范围。

## 设计

### 上游 API 用法

- `POST https://chanshui.dev/api/v1/audits`
  - Body: `{base_url, api_key, model, protocol?, timeout?, sections?}`
  - `protocol` 默认 `auto`;`timeout` 10–600 秒,默认 360;`sections` 省略或 `all` 或板块数组。
  - 板块:`fingerprint, injection, cache, tools, web, knowledge, token_inflation, thinking, deepseek_official, kimi_kvv, iq, vision`
  - 202 响应:`{id, status, sections, skipped, poll_url, expires_at}`;400/429/503 为错误(`Retry-After` 秒数)。
- `GET {poll_url}`(用返回的 `poll_url` 拼到 base URL):返回 `{id, model, status, probes[], verdict, created_at, expires_at}`。`verdict` 是对象,`total` 与各板块 key 都是对象;具体字段由上游决定,后端原样保存并在前端泛型渲染。
- 错误映射:429 → "每 IP 60 秒 1 次,请稍后重试"(带上 `Retry-After`);503 → "服务暂不接收";4xx/5xx → 带上游简短错误文本,不含密钥。

**错误契约(审查补充)**:项目 `common.ApiError` 固定返回 HTTP 200 + `{success:false,message}`,前端拿不到限流状态。因此本接口单独约定:
- service 层定义 `ChanshuiRateLimitError{RetryAfter int}`(实现 `error`);
- controller 识别该类型时返回 **HTTP 429**,响应头 `Retry-After: <秒>`,响应体 `{success:false, message, retry_after:<秒>}`;其它错误仍走 `common.ApiError`;
- 前端从 Axios 错误的 `response.status === 429` 和 `response.data.retry_after` 读取倒计时。

### 数据模型

新表 `chanshui_audits`(`model/chanshui_audit.go`),对齐 `model/channel_test_history.go` 风格:

| 字段 | 类型 | 说明 |
|---|---|---|
| `Id` | int PK | 本地主键 |
| `ChannelId` | int,index | 关联渠道 |
| `Model` | string | 被检测模型 |
| `Protocol` | string | auto/chat/anthropic/openai |
| `Sections` | text | 请求的板块 JSON(`common.Marshal`) |
| `RemoteId` | string | 上游检测 id |
| `PollUrl` | string | 上游轮询路径 |
| `Status` | string | 本地状态:queued/running/done/partial/cancelled/failed/expired |
| `Verdict` | text | 上游 verdict 原样 JSON |
| `Probes` | text | 上游 probes 原样 JSON |
| `ErrorMessage` | varchar(512) | 失败原因(脱敏) |
| `TotalScore` | float64 | 从 `verdict.total` 提取的总分,提取不到则 0 |
| `CreatedAt` / `UpdatedAt` / `FinishedAt` | bigint | Unix 秒 |
| `ExpiresAt` | bigint | 上游过期时间 |

辅助方法:`Insert`、`GetById`、`ListByChannel`、`UpdateStatus`、`SaveResult`、`Cleanup`(保留 30 天,仿 `CleanupChannelTestHistory`)。`TotalScore` 提取用 `gjson` 尝试 `verdict.total.score|total|value` 等常见键,取不到就留 0 并由前端展示原始 `total` 对象,避免把上游 schema 写死。

**分组关联表 `chanshui_audit_groups`**(`model/chanshui_audit.go`):字段 `AuditId` + `Group`,联合主键。发起检测时把 `channel.Group`(逗号分隔)展开写入多行。用户端按 `(group, model)` 查询时 join 这张表即可,三库都用普通 SQL,不碰 JSONB 操作符。渠道改分组时,历史记录的分组归属不回溯修改(记录的是检测当时的分组)。

迁移:在 `model/main.go` 的 `migrateDB()` AutoMigrate 列表(约 292 行旁)和 `migrateDBFast()` migrations 列表(约 353 行旁)各加 `&ChanshuiAudit{}`、`&ChanshuiAuditGroup{}`,启动清理时调用 `Cleanup`。

### Service 层

新文件 `service/chanshui.go`:

- `StartAudit(ctx, channelID, model, sections, protocol, timeout) (*model.ChanshuiAudit, error)`
  - 读取渠道,校验 `BaseURL`/`Key` 非空;组装上游请求(`common.Marshal`),`GetHttpClient().Do` 发送。
  - 成功则落一条本地记录(状态取上游返回值)及分组关联行,返回记录;失败返回可读错误,不写记录。
  - 密钥只存在于本次请求的 body,不进入日志。
- `PollAudit(ctx, recordID) (*model.ChanshuiAudit, error)`
  - GET `poll_url`,若 `done`/`partial` 则保存 verdict/probes/total 并标记完成;否则只更新状态。
  - 状态收敛(审查补充):终态为 `done`/`partial`/`cancelled`/`expired`/`failed`。上游 404/410 → `expired`;`cancelled` 按终态保存并停止;连续 3 次 5xx/网络错误 → `failed` 并停止(只记脱敏错误文本);单次瞬时错误维持原状态继续轮询。
  - `StartAudit` 失败不落库(无记录可展示),因此 `failed` 只由轮询阶段产生。
- `ListAudits(channelID, limit)` 调 model 层。
- `ListGroupModelScores(group, model, limit)` 调 model 层:join `chanshui_audit_groups`,只取终态且 `TotalScore > 0` 的记录,按时间倒序返回;同一时间点若有多渠道命中,取**最低分**作为该时间点的代表值(保守口径,最能反映掺水风险;响应里标注 `sample_count`)。不返回渠道任何字段。
- 常量 `chanshuiBaseURL = "https://chanshui.dev"`;板块白名单校验在 service 层做。

### Controller / 路由

新文件 `controller/chanshui.go`,沿用 `controller/upstream_quote.go` 的薄封装风格:

- `POST /api/chanshui/audits` — body `{channel_id, model, sections?, protocol?, timeout?}` → `StartAudit`
- `GET /api/chanshui/audits/:id` — 先 `PollAudit` 再返回最新记录(轮询不计费)
- `GET /api/chanshui/audits?channel_id=&limit=` — 管理员按渠道看历史列表

注册在 `router/api-router.go`,放进 `middleware.AdminAuth(), middleware.DisableCache()` 的管理路由组(参照 upstream-quotes 在第 242 行附近的定义)。

**用户只读接口**(仅登录用户,鉴权 `middleware.UserAuth()`):

- `GET /api/chanshui/public/scores?group=<分组>&model=<模型>&limit=20` — 返回 `{group, model, current_score, history:[{created_at, score, sample_count}]}`,只含终态有分数的记录,不含渠道字段。分组不存在或模型无记录时返回空列表(不报错)。

放在同一 controller 文件,但单独一个路由组,**必须挂 `UserAuth()` 且不能放进任何公开路由组**;同时不要复用管理端的返回结构(防止把渠道字段带出去)。未登录请求由中间件直接拒绝,controller 不做额外判断。

### 前端

- `web/default/src/features/channels/types.ts`:请求/响应类型;
- `web/default/src/features/channels/api.ts`:`startChanshuiAudit` / `getChanshuiAudit` / `listChanshuiAudits`,沿用既有 `api` 实例;
- 新 dialog `web/default/src/features/channels/components/dialogs/chanshui-audit-dialog.tsx`:
  - 输入:模型(从 `channel.Models` 下拉或输入)、板块(默认全选,可勾选)、协议/超时用默认值(高级项可折叠);
  - 发起后每 5 秒轮询 `GET /api/chanshui/audits/:id`,`done/partial/cancelled/expired/failed` 任一终态时停止;
  - 展示:总分卡 + 各板块 verdict(泛型 key/value 渲染)+ probes 状态列表 + 历史记录;
  - 429 时显示友好提示并按 `Retry-After` 禁用发起按钮。
- `channels-dialogs.tsx` 注册 `open === 'chanshui-audit'`;
- `data-table-row-actions.tsx` 在"Test Connection"旁加"掺水检测"入口;

**用户端(只读,按分组+模型)**:

- `web/default/src/features/pricing/components/model-details.tsx`:在 `TAB_VALUES`(`model-details.tsx:891`)加第 4 个 tab「检测报告」(与 Overview/Performance/API 并列);`/pricing/$modelId` 是公开路由(无 `_authenticated` 守卫),因此该 tab 必须按 `useAuthStore` 登录态条件渲染——未登录时**连 tab 都不显示**,而不是显示后报错;
- 新组件 `web/default/src/features/pricing/components/model-details-audit.tsx`:按当前用户可见的分组(复用 `getAvailableGroups` 与 `GroupBadge`)和 `$modelId` 调 `GET /api/chanshui/public/scores`,展示当前评分卡 + 历史时间线(分数 + 日期 + `sample_count`),**不显示渠道标识**;无记录时显示空状态;
- 对应 `web/default/src/features/pricing/api.ts` 加 `getModelAuditScores`;
- 入口:用户从侧边栏/控制台「模型价格」进 `/pricing` → 点模型卡片/表格行 → `ModelDetailsDrawer`(`model-details.tsx:1007`,与独立页 `/pricing/$modelId` 共用 `ModelDetailsContent`)→「检测报告」tab。两处都会出现,无需改 pricing 列表页;
- 用户端没有发起按钮,不计入 chanshui 的限流。

i18n:新增英文源串,补 en/zh 两个 locale(`bun run i18n:sync` 作为可选步骤,不在本次自动执行)。

### 文件清单

新增:
- `model/chanshui_audit.go`(含 `ChanshuiAuditGroup`)
- `service/chanshui.go`
- `controller/chanshui.go`
- `web/default/src/features/channels/components/dialogs/chanshui-audit-dialog.tsx`
- `web/default/src/features/pricing/components/model-details-audit.tsx`

修改:
- `model/main.go`(两处迁移列表 + 启动清理)
- `router/api-router.go`(管理路由组 + 用户只读路由组)
- `web/default/src/features/channels/types.ts`
- `web/default/src/features/channels/api.ts`
- `web/default/src/features/channels/components/channels-dialogs.tsx`
- `web/default/src/features/channels/components/data-table-row-actions.tsx`
- `web/default/src/features/pricing/components/model-details.tsx`(新增 tab)
- `web/default/src/features/pricing/api.ts`
- `web/default/src/i18n/locales/en.json`、`zh.json`

## 验证方式

按 `AGENTS.md` Rule 8,默认只做轻量检查:

- Go:`gofmt -l` 检查新增/修改的 4 个 Go 文件;必要时对相关包做编译级静态检查。
- 前端:对新增/修改的 TS/TSX 做类型检查(如 `tsc --noEmit`),不跑 `bun run build`、不启开发服务器。
- 不跑单测、不跑集成测试、不装依赖;是否在真实渠道上端到端试一次由你决定(会产生上游检测请求并消耗 token)。

## 审查结论与已定调用

独立审查提出 3 个会影响实现的问题,均在本设计中定好,不需要你再决定:

1. 429 状态与 `Retry-After` 如何到前端 → 见"错误契约",controller 对限流单独返回 HTTP 429。
2. `cancelled`/失败如何收敛 → 见"状态收敛":终态五种,连续 3 次瞬时错误落 `failed`。
3. 多 key 渠道用哪个 key → 见"约束":本地 `firstEnabledKey`,跳过禁用项且不改轮询索引。

**后续确认的用户可见范围**:

- 用户能看到分组,按 `(分组, 模型)` 看评分与历史;不显示具体渠道。
- 同一时间点多渠道命中时取最低分作代表值(保守口径),这是我定的调用,若想改成"最近一次"或"平均分"告诉我。
- 用户端只读,不开放发起入口(避免 token 消耗和限流)。

## 待定 / 留给实现者

- 总分字段从 `verdict.total` 提取的具体键名,以首次真实响应为准;泛型兜底已覆盖。
- "掺水检测"入口放行操作菜单还是测试 dialog 内的标签页,实现时按现有 UI 约定选一个并说明。
- 是否需要把 `chanshui.dev` 域名做成可配置项:默认硬编码,若后续要支持自建实例再加 `Option`。
