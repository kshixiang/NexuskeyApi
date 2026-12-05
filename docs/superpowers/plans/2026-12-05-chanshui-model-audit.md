# 渠道掺水检测（chanshui.dev）实现计划

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 管理员可对渠道+模型发起 chanshui.dev 质量检测并查看渠道维度历史；登录用户在模型详情页按 `(分组, 模型)` 只读查看评分与历史，未登录不可见。

**Architecture:** 后端新增 model/service/controller 三层：model 存检测记录与分组关联；service 调上游异步 API 并轮询、聚合用户端分数；controller 分管理端与用户端两组路由。前端在渠道列表加发起弹窗，在 pricing 模型详情加只读 tab。

**Tech Stack:** Go 1.25 / Gin / GORM；React 19 / TypeScript / TanStack Router / Base UI / Tailwind；Bun

**Spec:** `docs/superpowers/specs/2026-12-05-chanshui-model-audit-design.md`

## Global Constraints

- JSON 用 `common.Marshal` / `common.Unmarshal` / `common.DecodeJson`；不直接 import `encoding/json` 做 marshal/unmarshal。
- 三种数据库（SQLite / MySQL >= 5.7.8 / PostgreSQL >= 9.6）兼容；`group` 列用 `commonGroupCol`；JSON 存 `type:text`，不用 JSONB。
- 时间用 `common.GetTimestamp()`（Unix 秒）。
- 不改受保护的 new-api / QuantumNous 标识。
- **按 `AGENTS.md` Rule 8：默认只做轻量语法/静态检查（gofmt、类型检查），不跑单测、build、dev server、依赖安装。**
- 前端包管理器用 Bun。

## Review Focus

- 上游 429：应返回 HTTP 429 + `Retry-After` 头；只有 message 会让前端无法倒计时。
- 未登录访问用户端接口：必须被 `UserAuth()` 拒绝；漏挂就泄露数据。
- 同一时间点同分组同模型多渠道命中：应取最低分且标注样本数；取平均会掩盖掺水。
- 密钥：不应出现在任何响应、日志、数据库；多 key 渠道不应取到禁用 key。
- 上游 `cancelled` / 404 / 410 / 连续 5xx：应收敛为终态停止轮询；一直 running 会让前端无限转圈。

---

### Task 1: Model 层——检测记录与分组关联

**Files:**
- Create: `model/chanshui_audit.go`
- Modify: `model/main.go:258-293`（`migrateDB` AutoMigrate 列表）、`model/main.go:316-354`（`migrateDBFast` migrations 列表）

**Interfaces:**
- Produces: `model.ChanshuiAudit`、`model.ChanshuiAuditGroup`；`func InsertChanshuiAudit(a *ChanshuiAudit) error`、`func GetChanshuiAudit(id int) (*ChanshuiAudit, error)`、`func UpdateChanshuiAudit(a *ChanshuiAudit) error`、`func ListChanshuiAuditsByChannel(channelID, limit int) ([]ChanshuiAudit, error)`、`func ListChanshuiGroupScores(group, modelName string, limit int) ([]ChanshuiGroupScore, error)`、`func CleanupChanshuiAudits(maxAgeSeconds int64)`、`type ChanshuiGroupScore struct { CreatedAt int64; Score float64; SampleCount int }`

- [ ] **Step 1: 写 model/chanshui_audit.go 的结构体**

```go
type ChanshuiAudit struct {
    Id           int     `json:"id" gorm:"primaryKey"`
    ChannelId    int     `json:"channel_id" gorm:"index"`
    Model        string  `json:"model" gorm:"type:varchar(191)"`
    Protocol     string  `json:"protocol" gorm:"type:varchar(32)"`
    Sections     string  `json:"sections" gorm:"type:text"`
    RemoteId     string  `json:"remote_id" gorm:"type:varchar(64);index"`
    PollUrl      string  `json:"poll_url" gorm:"type:varchar(255)"`
    Status       string  `json:"status" gorm:"type:varchar(32)"`
    Verdict      string  `json:"verdict" gorm:"type:text"`
    Probes       string  `json:"probes" gorm:"type:text"`
    ErrorMessage string  `json:"error_message" gorm:"type:varchar(512)"`
    TotalScore   float64 `json:"total_score"`
    CreatedAt    int64   `json:"created_at" gorm:"bigint;index"`
    UpdatedAt    int64   `json:"updated_at" gorm:"bigint"`
    FinishedAt   int64   `json:"finished_at" gorm:"bigint"`
    ExpiresAt    int64   `json:"expires_at" gorm:"bigint"`
}

type ChanshuiAuditGroup struct {
    AuditId int    `json:"audit_id" gorm:"primaryKey"`
    Group   string `json:"group" gorm:"type:varchar(64);primaryKey"`
}

type ChanshuiGroupScore struct {
    CreatedAt   int64   `json:"created_at"`
    Score       float64 `json:"score"`
    SampleCount int     `json:"sample_count"`
}
```

- [ ] **Step 2: 写 CRUD 与聚合查询**

- `InsertChanshuiAudit(a *ChanshuiAudit) error`：补 `CreatedAt`/`UpdatedAt`（为 0 时），`DB.Create(a)`；同事务写 `ChanshuiAuditGroup` 行——遍历 `strings.Split(channel.Group, ",")` 去空格去重。
- `GetChanshuiAudit(id int)`、`UpdateChanshuiAudit(a *ChanshuiAudit) error`（补 `UpdatedAt`，`DB.Save(a)`）。
- `ListChanshuiAuditsByChannel(channelID, limit int)`：按 `created_at DESC` 限 `limit`，limit 非法时取 100。
- `ListChanshuiGroupScores(group, modelName string, limit int)`：join `chanshui_audit_groups`（用 `commonGroupCol` 引用 group 列），条件 `status IN ('done','partial') AND total_score > 0 AND model = ?`，按 `created_at DESC, id DESC` 取全部（最多 500）；按 `CreatedAt` 分桶，桶内取最低分，`SampleCount` 为桶内记录数，最后按时间倒序截 `limit`。
- `CleanupChanshuiAudits(maxAgeSeconds int64)`：默认 30 天，先删关联表再删主表（`WHERE created_at < cutoff`），失败写 `common.SysLog`。

- [ ] **Step 3: 注册迁移**

在 `model/main.go` 两处列表加 `&ChanshuiAudit{}` 和 `&ChanshuiAuditGroup{}`；在启动清理逻辑（`CleanupChannelTestHistory` 调用点附近）加 `CleanupChanshuiAudits(30*24*3600)`。

- [ ] **Step 4: 语法检查**

Run: `gofmt -l model/chanshui_audit.go model/main.go`（期望无输出）
Run: `go vet ./model/`

- [ ] **Step 5: Commit**

```bash
git add model/chanshui_audit.go model/main.go && git commit -m "feat(chanshui): add audit and group association models"
```

---

### Task 2: Service 层——上游 API 调用、轮询、聚合

**Files:**
- Create: `service/chanshui.go`

**Interfaces:**
- Consumes: Task 1 的全部 model 函数与结构体。
- Produces:
  - `type ChanshuiRateLimitError struct { RetryAfter int }`，实现 `Error() string`
  - `func IsChanshuiRateLimitError(err error) (int, bool)`
  - `func StartAudit(ctx context.Context, channelID int, modelName string, sections []string, protocol string, timeout int) (*model.ChanshuiAudit, error)`
  - `func PollAudit(ctx context.Context, recordID int) (*model.ChanshuiAudit, error)`
  - `func ListAudits(channelID, limit int) ([]model.ChanshuiAudit, error)`
  - `func ListGroupScores(group, modelName string, limit int) ([]model.ChanshuiGroupScore, error)`

- [ ] **Step 1: 写常量、错误类型、key 选择**

```go
const chanshuiBaseURL = "https://chanshui.dev"

var chanshuiSections = map[string]bool{
    "fingerprint": true, "injection": true, "cache": true, "tools": true,
    "web": true, "knowledge": true, "token_inflation": true,
    "thinking": true, "deepseek_official": true, "kimi_kvv": true,
    "iq": true, "vision": true,
}

type ChanshuiRateLimitError struct{ RetryAfter int }
func (e *ChanshuiRateLimitError) Error() string { ... }
func IsChanshuiRateLimitError(err error) (int, bool) { ... } // errors.As
```

`firstEnabledKey(channel *model.Channel) (string, error)`：遍历 `channel.GetKeys()`，用 `channel.ChannelInfo.MultiKeyStatusList` 跳过非 enabled 项（missing 视为 enabled），返回第一个；无可用 key 返回错误。**不调用 `GetNextEnabledKey()`**（会改轮询索引）。

- [ ] **Step 2: 实现 `StartAudit`**

- 调 `model.GetChannelById(channelID, false)`（`model/channel.go:398`，第二参 `selectAll=false` 不预加载全部密钥），校验 err、`BaseURL` 非空、`firstEnabledKey` 成功。
- `sections` 校验白名单；空则用 `all`；`protocol` 空用 `auto`；`timeout` 不在 10–600 用 360。
- 请求体 struct 字段 `json:"base_url"` / `api_key` / `model` / `protocol,omitempty` / `timeout,omitempty` / `sections,omitempty`，用 `common.Marshal`，`http.NewRequestWithContext` POST `{chanshuiBaseURL}/api/v1/audits`，`Content-Type: application/json`。
- 用 `service.GetHttpClient()`（复用 SSRF 防护）发送；读 body 限 1MB。
- 202：解析响应（`expires_at` 支持 number 或缺失），落 `model.ChanshuiAudit`（状态取上游 `status`，`RemoteId`、`PollUrl`、`Sections`、`Protocol` 等），`TotalScore=0`；调用 `InsertChanshuiAudit`。
- 429：解析 `Retry-After`（秒，整数或 HTTP-date 均可先只支持整数，失败默认 60），返回 `*ChanshuiRateLimitError`。
- 其他非 202：返回带状态码的脱敏错误（不含 key）。

- [ ] **Step 3: 实现 `PollAudit`**

- `GetChanshuiAudit(recordID)`；终态（`done/partial/cancelled/expired/failed`）直接返回。
- GET `{chanshuiBaseURL}{record.PollUrl}`（PollUrl 已是 `/api/v1/audits/...`）；解析 `status`、`verdict`、`probes`、`expires_at`。
- `done/partial`：`Verdict`/`Probes` 用 `common.Marshal` 存字符串；用 `gjson.Get(verdictRaw, "total.score")` 等键依次尝试取 `TotalScore`；`FinishedAt=now`；`Save`。
- `cancelled`：状态落 `cancelled`，`FinishedAt=now`。
- 404/410：状态落 `expired`，`FinishedAt=now`。
- 5xx/网络错误：连续计数存 process 内 map（key 为 recordID，累计 3 次落 `failed` + 脱敏 `ErrorMessage`）；单次维持原状态只更新 `UpdatedAt`。
- 更新 `UpdatedAt` 后 `UpdateChanshuiAudit`。

- [ ] **Step 4: 实现 `ListAudits` / `ListGroupScores`**

直接转调 Task 1 的 model 函数。

- [ ] **Step 5: 语法检查**

Run: `gofmt -l service/chanshui.go && go vet ./service/`

- [ ] **Step 6: Commit**

```bash
git add service/chanshui.go && git commit -m "feat(chanshui): add audit service with polling and score aggregation"
```

---

### Task 3: Controller 与路由

**Files:**
- Create: `controller/chanshui.go`
- Modify: `router/api-router.go:242`（管理路由组后）、`router/api-router.go` 中 `UserAuth()` 路由组附近

**Interfaces:**
- Consumes: Task 2 全部 service 函数与 `IsChanshuiRateLimitError`。
- Produces: HTTP 接口（见下）。

- [ ] **Step 1: 写 controller**

```go
func StartChanshuiAudit(c *gin.Context)
func GetChanshuiAudit(c *gin.Context)
func ListChanshuiAudits(c *gin.Context)
func GetChanshuiModelScores(c *gin.Context)
```

- `StartChanshuiAudit`：`common.DecodeJson(c.Request.Body, &input)` 解析 `{channel_id int, model string, sections []string, protocol string, timeout int}`；校验 `channel_id > 0` 且 `model != ""`；调 service；429 时 `c.Header("Retry-After", strconv.Itoa(retryAfter)); c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message": ..., "retry_after": retryAfter})`；其他错误 `common.ApiError`；成功 `common.ApiSuccess(c, record)`。
- `GetChanshuiAudit`：`id, _ := strconv.Atoi(c.Param("id"))`，调 `PollAudit`，返回记录；`common.ApiError`。
- `ListChanshuiAudits`：`channel_id` query + `limit`，调 `ListAudits`。
- `GetChanshuiModelScores`：`group`/`model` query，必填校验；调 `ListGroupScores`；返回 `gin.H{"group": group, "model": modelName, "current_score": first.Score（无记录 0）, "history": scores}`。**只返回这三个字段，不得返回 `model.ChanshuiAudit`。**

- [ ] **Step 2: 注册路由**

在 `router/api-router.go`：
- 管理端（在 `upstreamQuoteRoute` 之后新建组）：`chanshuiRoute := apiRouter.Group("/chanshui", middleware.AdminAuth(), middleware.DisableCache())`，注册 `POST /audits`、`GET /audits/:id`、`GET /audits`。
- 用户端（找现有 `UserAuth()` 组，例如 tokenRoute 附近）：`chanshuiPublicRoute := apiRouter.Group("/chanshui/public", middleware.UserAuth())`，注册 `GET /scores` → `GetChanshuiModelScores`。**不要带 AdminAuth，不要挂到公开路由。**

- [ ] **Step 3: 语法检查**

Run: `gofmt -l controller/chanshui.go router/api-router.go && go vet ./controller/ ./router/`

- [ ] **Step 4: Commit**

```bash
git add controller/chanshui.go router/api-router.go && git commit -m "feat(chanshui): add admin and user audit routes"
```

---

### Task 4: 前端管理端——发起弹窗与入口

**Files:**
- Modify: `web/default/src/features/channels/types.ts`
- Modify: `web/default/src/features/channels/api.ts`
- Create: `web/default/src/features/channels/components/dialogs/chanshui-audit-dialog.tsx`
- Modify: `web/default/src/features/channels/components/channels-dialogs.tsx:19-54`
- Modify: `web/default/src/features/channels/components/data-table-row-actions.tsx:216-223`

**Interfaces:**
- Produces:
  - `ChanshuiAuditRecord`（含 `id, channel_id, model, status, total_score, sections, verdict, probes, error_message, created_at, finished_at`）
  - `startChanshuiAudit(data: {channel_id: number; model: string; sections?: string[]; protocol?: string; timeout?: number}): Promise<ChanshuiAuditRecord>`
  - `getChanshuiAudit(id: number): Promise<ChanshuiAuditRecord>`
  - `listChanshuiAudits(channelId: number, limit?: number): Promise<ChanshuiAuditRecord[]>`

- [ ] **Step 1: types.ts 与 api.ts**

在 types.ts 加 `ChanshuiAuditRecord`；在 api.ts 用既有 `api` 实例加三个函数，路径对应 Task 3。注意 Axios 错误里 429 的 `response.data.retry_after`。

- [ ] **Step 2: 写弹窗组件**

新组件 `ChanshuiAuditDialog`，props `{open: boolean; onOpenChange: (v: boolean) => void}`，从 `useChannels()` 取 `currentRow`。内容：
- 模型下拉（选项来自 `currentRow.models` 逗号拆分）、板块 checkbox 默认全选（11 个枚举）、协议/超时用默认值不暴露输入；
- 发起按钮调 `startChanshuiAudit`，成功后进入轮询态：`setInterval` 每 5 秒 `getChanshuiAudit(record.id)`，终态（`done/partial/cancelled/expired/failed`）停；
- 展示：总分卡（`total_score`）、板块明细（`verdict` 对象泛型遍历 key/value）、`probes` 状态列表、按渠道的历史列表；
- 429：显示「请 N 秒后重试」并禁用按钮 N 秒；
- 关闭时清理 interval。

- [ ] **Step 3: 注册入口**

`channels-dialogs.tsx` 引入组件并挂 `open === 'chanshui-audit'`；`data-table-row-actions.tsx` 在「Test Connection」下拉项旁加「掺水检测」`DropdownMenuItem`，`onClick` 调 `setOpen('chanshui-audit')`（从 `useChannels()` 取）。

- [ ] **Step 4: 类型检查**

Run: `cd web/default && bunx tsc --noEmit -p tsconfig.json`（只报告错误，不构建）

- [ ] **Step 5: Commit**

```bash
git add web/default/src/features/channels && git commit -m "feat(chanshui): add admin audit dialog"
```

---

### Task 5: 前端用户端——模型详情「检测报告」tab

**Files:**
- Modify: `web/default/src/features/pricing/api.ts`
- Create: `web/default/src/features/pricing/components/model-details-audit.tsx`
- Modify: `web/default/src/features/pricing/components/model-details.tsx:891-901, 928-943`
- Modify: `web/default/src/i18n/locales/en.json`、`web/default/src/i18n/locales/zh.json`

**Interfaces:**
- Consumes: `getAvailableGroups(props.model, props.usableGroup)`（`model-details.tsx:605` 已有）、`useAuthStore`（`@/stores/auth-store`）、`GroupBadge`。
- Produces: `getModelAuditScores(group: string, model: string): Promise<{group: string; model: string; current_score: number; history: {created_at: number; score: number; sample_count: number}[]}>`

- [ ] **Step 1: api.ts 加函数**

`getModelAuditScores` 调 `GET /api/chanshui/public/scores`，参数 `params: {group, model}`。

- [ ] **Step 2: 写 model-details-audit.tsx**

props `{ model: string; groups: string[] }`。组件内：
- `useState<string>` 当前分组，默认 `groups[0] ?? ''`；
- 用 `useQuery`（TanStack）调 `getModelAuditScores(group, model)`，无记录时显示空状态文案；
- 展示当前评分卡 + 历史表格（日期 / 分数 / 样本数）+ 口径说明「同一时间点多渠道取最低分」；
- **不渲染任何渠道字段**。

- [ ] **Step 3: 改 model-details.tsx**

- `TAB_VALUES` 加 `'audit'`，`TAB_META.audit = { icon: ShieldCheck, labelKey: 'Audit Report' }`；
- `TabsList` 渲染时对 `value === 'audit'` 加登录态判断：读 `useAuthStore.getState().auth.user`（或 hook），未登录**不渲染该 trigger 与 content**；
- `TabsContent value='audit'` 渲染 `<ModelDetailsAudit model={props.model.model_name} groups={getAvailableGroups(...)} />`。

- [ ] **Step 4: i18n**

在 en.json 与 zh.json 加键：`Audit Report` / `Current Score` / `History` / `Sample Count` / `No audit report for this model in this group` / `Lowest score across channels at the same time` 及对应中文。不运行 `bun run i18n:sync`。

- [ ] **Step 5: 类型检查**

Run: `cd web/default && bunx tsc --noEmit -p tsconfig.json`

- [ ] **Step 6: Commit**

```bash
git add web/default/src/features/pricing web/default/src/i18n/locales && git commit -m "feat(chanshui): add user-facing audit report tab"
```

---

### Task 6: 收尾核对

- [ ] **Step 1: 全量语法检查**

Run: `gofmt -l model/chanshui_audit.go model/main.go service/chanshui.go controller/chanshui.go router/api-router.go`
Run: `go vet ./model/ ./service/ ./controller/ ./router/`
Run: `cd web/default && bunx tsc --noEmit -p tsconfig.json`

- [ ] **Step 2: 对照 spec 核对**

逐条确认：`(group, model)` 查询、未登录不可见、429 契约、终态收敛、多 key 跳过禁用、密钥不入库不回显、三库兼容、迁移两处都加。

- [ ] **Step 3: 报告**

说明改动文件、验证结果（明确只做了静态检查、未跑测试/构建），并提醒是否要在真实渠道上试一次（会产生检测请求与 token 消耗）。
