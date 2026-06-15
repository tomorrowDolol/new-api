# APIMart 渠道配置指南

本文档描述如何在 New API 后台创建 APIMart (gpt-image-2) 图像生成渠道，包括推荐配置、回滚步骤和常见问题排查。

---

## 1. 前置条件

| 项目 | 要求 |
|------|------|
| APIMart 账号 | 已注册并获取 API Key |
| 网络连通 | 服务器可访问 `https://api.apimart.ai`（或自建网关地址） |
| New API 版本 | >= 1.0（含 TaskAdaptor 异步任务框架） |

---

## 2. 创建渠道步骤

### Step 1: 登录 New API 管理后台

访问 `https://<your-new-api-domain>/panel/channel` 进入渠道管理页面。

### Step 2: 新建渠道

点击 **"添加新的渠道"**，填写以下字段：

#### 基础配置

| 字段 | 值 | 说明 |
|------|-----|------|
| **类型 (Type)** | `APIMart` | 选择类型 **APIMart**（ChannelType=58）。若后台下拉无此项（旧镜像），先用 ChannelTypeCustom + 手动指定 API type=39，或升级镜像 |
| **名称** | `APIMart-gpt-image-2` | 自定义显示名称 |
| **BaseURL** | `https://api.apimart.ai` | APIMart API 地址。如使用代理/网关，填写网关地址 |
| **密钥 (Key)** | `sk-xxxxx` | 从 APIMart 控制台获取的 API Key |
| **模型 (Models)** | `gpt-image-2` | 仅支持此模型 |

> **注意**: BaseURL 不含路径后缀。`BuildRequestURL()` 会自动拼接 `/v1/images/generations` 和 `/v1/tasks/{task_id}`。

#### 模型配置

在 **模型** 字段中填写：
```
gpt-image-2
```

APIMart 当前仅支持单一模型 `gpt-image-2`。如需映射别名（如 `dall-e-3` -> `gpt-image-2`），可在 Model Mapping 中配置。

### Step 3: 配置 Group（用户组）

#### 方案 A: 复用现有 `image` 组（推荐用于全量切换）

将渠道分配到已有的 `image` 用户组：
```
Group: image
```

这样所有已配置 `image` 组的用户请求会自动路由到 APIMart。

#### 方案 B: 新建 `apimart` 灰度组（推荐用于灰度发布）

1. 在 **用户管理 -> 用户组** 中新建组 `apimart`
2. 将渠道 Group 设为 `apimart`
3. 将少量测试用户加入 `apimart` 组
4. 验证无问题后，批量迁移用户到新组

```
Group: apimart
```

### Step 4: 测试验证

使用 curl 或 ImgX 发送测试请求：

```bash
# 文生图测试
curl -X POST https://<your-new-api-domain>/v1/images/generations \
  -H "Authorization: Bearer <your-user-token>" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-image-2",
    "prompt": "a cute cat sitting on a windowsill",
    "n": 1,
    "size": "1024x1024"
  }'
```

预期响应（OpenAI Images API 格式）：
```json
{
  "created": 1718000000,
  "data": [
    {"url": "https://cdn.apimart.ai/xxx.png"}
  ]
}
```

---

## 3. 推荐配置

### 渠道参数

| 参数 | 推荐值 | 说明 |
|------|--------|------|
| **优先级** | `0`（最高）或与现有渠道相同 | APIMart 作为主用渠道时设最高 |
| **权重** | `100` | 单渠道场景权重无关紧要 |
| **并发限制** | `5` | APIMart 异步任务模式，实际并发受轮询间隔控制 |
| **超时时间** | `600s`（同步包装器 TotalTimeout） | 含初始延迟 15s + 轮询间隔 4s * N 次 |

### ImgX 端配置（Slice #5）

ImgX Studio 需要以下适配以正确处理 APIMart 错误格式：

```javascript
// APIMart error type 映射
const APIMART_ERROR_MAP = {
  'apimart_timeout':     { msg: '图片生成超时，请稍后重试', retryable: true },
  'apimart_failed':      { msg: '生成失败', retryable: false },
  'apimart_submit_error': { msg: '请求提交失败', retryable: false },
  'apimart_upstream_error': { msg: '上游服务异常', retryable: true },
  'apimart_network_error':  { msg: '网络连接异常', retryable: true },
  'apimart_malformed_response': { msg: '响应解析失败', retryable: false },
};
```

---

## 4. Size 映射参考表

OpenAI 像素尺寸 <-> APIMart (ratio, resolution) 对应关系：

| OpenAI Size | APIMart Ratio | APIMart Resolution | 用途 |
|-------------|---------------|-------------------|------|
| `1024x1024` | `1:1` | `2k` | 正方形标准 |
| `1024x1536` | `2:3` | `2k` | 竖版肖像 |
| `1536x1024` | `3:2` | `2k` | 横版风景 |
| `2048x2048` | `1:1` | `4k` | 正方形高清 |
| `3840x2160` | `16:9` | `4k` | 宽屏横版 |
| `2160x3840` | `9:16` | `4k` | 宽屏竖版 |
| `auto` | `auto` | `1k` | 服务端自适应 |

> 不支持的尺寸（如 `512x512`, `256x256`, `768x1344` 等）不会报错，而是静默降级为 APIMart 默认值 (`1:1` / `1k`)。

---

## 5. 字段兼容性说明

以下 OpenAI Images API 字段会被 **静默丢弃**（记录 debug 日志但不传递给 APIMart）：

| OpenAI 字段 | 行为 | 日志级别 |
|------------|------|---------|
| `quality` | 忽略 | Debug |
| `response_format` | 忽略（始终返回 URL） | Debug |
| `style` | 忽略 | Debug |
| `n` (>1) | 强制 clamp 为 1 | Warn |

---

## 6. 回滚步骤 (Rollback)

当需要从 APIMart 切回原渠道（如 nowcoding.ai / 其他提供商）时：

### 快速回滚（同 Group 内切换）

1. **进入渠道管理** → 找到 APIMart 渠道
2. **禁用渠道**：点击 **"编辑"** → 将状态设为 **"禁用"**
3. **确认流量路由**：同一 Group 中的其他启用渠道会自动接管请求
4. **监控日志**：观察是否还有 `apimart` 相关错误

```bash
# 验证回滚：检查最近的 APIMart 请求是否归零
grep "\[APIMart\]" /var/log/new-api/*.log | tail -5
# 如果没有输出，说明回滚成功
```

### 完整回滚（替换为其他渠道）

1. **禁用 APIMart 渠道**（同上）
2. **新建/启用替代渠道**：
   - Type: 选择目标提供商类型
   - BaseURL: 目标 API 地址
   - Key: 目标 API Key
   - Models: `gpt-image-2`（或对应模型名）
   - Group: 与 APIMart 相同的 Group
3. **测试替代渠道**：发送相同的测试请求
4. **清理**：确认稳定运行 24h 后可删除 APIMart 渠道

### 紧急回滚（一键禁用）

如果 APIMart 出现大规模故障：

```bash
# 通过 API 直接禁用渠道（需管理员 Token）
curl -X PUT https://<new-api-admin>/api/channel/<channel_id> \
  -H "Authorization: Bearer <admin-token>" \
  -H "Content-Type: application/json" \
  -d '{"status": 0}'
```

---

## 7. 常见问题排查

### Q1: 提交请求返回 502 "apimart_submit_error"

**可能原因**:
- API Key 无效或过期
- 账户余额不足
- IP 被封禁

**排查步骤**:
```bash
# 直接测试 APIMart 连通性
curl -X POST https://api.apimart.ai/v1/images/generations \
  -H "Authorization: Bearer <your-key>" \
  -H "Content-Type: application/json" \
  -d '{"model":"gpt-image-2","prompt":"test","n":1,"size":"1:1","resolution":"1k"}'
```

检查返回的 `code` 字段：
- `401` → Key 无效
- `403` → 账户被封禁
- `429` → 频率限制
- `400` → 请求参数错误

### Q2: 任务一直处于 processing 状态（超时）

**可能原因**:
- APIMart 上游处理队列拥堵
- 图片复杂度过高导致长时间渲染
- 网络层丢包导致 poll 请求丢失

**排查步骤**:
1. 检查日志中的 `round` 计数和 `progress` 值:
   ```
   [APIMart] task_id=xxx stage=poll round=150 status=processing progress=99
   ```
2. 如果 `progress` 长时间不变（如连续 10 次轮询都是同一个值），可能是上游卡死
3. 默认超时 600s（10分钟），超时后返回 504

### Q3: 图生图 (edits) 返回纯文生图结果

**可能原因**:
- Multipart 请求未包含 `image` 字段
- 文件大小超过 20MB 限制
- Content-Type 不是 `multipart/form-data`

**排查步骤**:
1. 确认请求 Content-Type 包含 `multipart/form-data`
2. 确认字段名为 `image`（不是 `file`、`img` 等）
3. 确认文件 <= 20MB

### Q4: 返回 504 Gateway Timeout

**含义**: 任务提交成功但在轮询期限内未完成。

**处理**:
- 这是 **预期行为**（非 bug），表示 APIMart 渲染耗时超过阈值
- 客户端应提示用户"生成超时，请重试"
- 可考虑降低分辨率（从 `4k` 改为 `2k`）减少渲染时间

### Q5: Size 不支持的警告

**现象**: 日志出现 `unsupported size format for APIMart: "512x512"`

**说明**: 这不是错误。不支持的尺寸会降级为 APIMart 默认值 (`1:1` / `1k`)。
如需严格校验，可在调用方做前置过滤。

### Q6: 如何区分 APIMart 错误和其他渠道错误？

APIMart 所有错误响应都遵循统一格式：

```json
{
  "error": {
    "message": "...",
    "type": "apimart_xxx",
    "task_id": "xxx",
    "stage": "submit|poll|parse",
    "elapsed_seconds": 123,
    "raw_snippet": "..."
  }
}
```

关键字段：
- `type`: 6 种分类之一（timeout/failed/submit_error/upstream_error/network_error/malformed_response）
- `task_id`: 用于在 APIMart 控制台追踪
- `stage`: 出错阶段
- `elapsed_seconds`: 仅 timeout 有值

### Q7: 日志字段说明

结构化日志格式：
```
[APIMart] task_id=<id> mode=text2img|img2img stage=submit|poll status=ok|completed|processing|error|timeout|failed [key=value ...]
```

| 字段 | 含义 |
|------|------|
| `task_id` | APIMart 任务 ID |
| `mode` | `text2img`（文生图）或 `img2img`（图生图） |
| `stage` | `submit`（提交）/ `poll`（轮询）/ `parse`（解析） |
| `status` | 结果状态 |
| `latency_ms` | 该阶段耗时（毫秒） |
| `round` | 当前轮询次数 |
| `images` | 完成时的图片数量 |
| `total_elapsed_s` | 总耗时（秒） |
| `progress` | 处理进度百分比 |
| `elapsed_s` | 超时时已耗时间 |

---

## 8. 监控告警建议

| 指标 | 告警条件 | 建议 |
|------|---------|------|
| `apimart_timeout` 错误率 | > 5% (1min) | 检查 APIMart 上游健康状态 |
| `apimart_failed` 错误率 | > 10% (5min) | 检查内容策略/配额 |
| `apimart_submit_error` | 任何突增 | 检查 Key 有效性 |
| 平均轮询 round > 100 | 持续 | 考虑扩容或降低分辨率 |
| P99 延迟 > 120s | 持续 | APIMart 可能拥塞 |

---

## 9. 架构概览

```
┌──────────┐     POST /v1/images/generations      ┌─────────────┐
│          │ ──────────────────────────────────▶  │             │
│  ImgX /  │                                      │   APIMart   │
│  Client  │ ◀── task_id ───────────────────────  │   API       │
│          │                                      │             │
│          │ ───── GET /v1/tasks/{task_id} ────▶  │  (Async)    │
│          │ ◀── status + result (poll loop) ────  │             │
└──────────┘                                      └─────────────┘
     ▲                                                    │
     │              ┌──────────────────────┐               │
     └──────────────│  New API (SyncWrapper)│◀──────────────┘
                    │  - Submit            │
                    │  - Sleep 15s         │
                    │  - Poll every 4s     │
                    │  - Timeout 600s      │
                    └──────────────────────┘
                              │
                     NormalizeSuccessResult
                         /          \
                   ImageResponse   APIMartErrorBody
                   (OpenAI格式)    (结构化错误)
```
