# 优量引擎 · 平台间图片与视频生成 API v1

供合作平台的后端服务使用。合作平台负责用户登录、订单收款和业务授权。优量引擎按外部用户分别管理钱包、任务和资源，提供报价、生成、结算及对账接口。

**首次联调建议**　先开户、查余额、查模型并获取报价。确认模型和扣费上限后再提交任务。网络超时时，使用原业务标识和完全相同的请求重试。

## 1. 地址与权限

```text
https://ai.youliangengine.com/api/partner/v1/users/{externalId}
```

所有路径均相对上述用户地址，根路径不追加 `/`。平台身份由服务端凭据确定，调用方只需提供本平台内唯一且稳定的 `externalId`。请从可信业务会话解析用户身份，避免直接接受前端传入的用户 ID。

| 凭据 | 用途 | 请求头 |
| --- | --- | --- |
| 生成密钥 | 开户、查询用户和钱包、读流水、上传下载、报价及生成 | `Authorization: Bearer <生成密钥>` |
| 充值密钥 | 仅限下方两个 `/recharges/{orderId}` 接口 | `Authorization: Bearer <充值密钥>` |

密钥分别交给创作服务和结算服务保管，仅通过 HTTPS 请求头传递。禁止下发到浏览器、移动端或小程序，禁止写入 URL、代码库和日志。请求请省略 `Cookie`、`Origin` 和 `Sec-Fetch-Site`。服务端无需传递用户密码或方舟密钥。

每种凭据在同一平台下共享每分钟 600 次 GET 和 60 次非 GET 配额，报价也占用非 GET 配额。任务创建和上传另受用户级频率限制。轮询时按总并发量安排间隔，收到限流响应时放慢请求。

| 标识 | 生成方 | 约束与作用域 |
| --- | --- | --- |
| `externalId` | 合作平台 | 1–64 位英文字母、数字、下划线或短横线。一个平台下一个标识对应一个独立账户 |
| `orderId` | 合作平台结算服务 | 同上。平台内全局唯一，不可在其他用户下复用 |
| `Idempotency-Key` | 合作平台创作服务 | 同一字符集，1–96 位。每个用户的每次新生成意图分配一个值 |
| `taskId`、`resourceId`、`billingOrderId`、`ledgerId` | 优量引擎 | 原样保存，分别指向任务、资源、计费订单和账本流水 |

标识区分大小写，建议使用内部随机 ID。URL 路径和日志中请勿使用姓名、电话、邮箱等个人信息。

## 2. 接口速查

| 方法 | 用户地址后的路径 | 用途 |
| --- | --- | --- |
| PUT | 无 | 以空请求体开户，重复调用返回已有账户 |
| GET | 无 | 查询用户 |
| GET | `/balance` | 查看可用及冻结余额 |
| GET | `/ledger?limit=20&offset=0` | 查看钱包原始流水 |
| PUT | `/recharges/{orderId}` | 按已确认的外部订单充值，使用充值密钥 |
| GET | `/recharges/{orderId}` | 查充值回执，使用充值密钥 |
| GET | `/models` | 获取当前用户可用的模型和价目 |
| POST | `/resources` | 上传单张参考图片 |
| POST | `/quotes` | 对本次创作报价 |
| POST | `/tasks` | 预扣并提交异步生成任务 |
| GET | `/tasks/{taskId}` | 查询进度、产物和计费状态 |
| POST | `/tasks/{taskId}/cancel` | 以空请求体取消任务 |
| GET | `/resources/{resourceId}/content` | 鉴权下载原始媒体文件 |

JSON 请求使用 UTF-8 和 `Content-Type: application/json`，正文只接受单个对象，最大 64 KiB，拒绝未知字段。除下载成功时返回二进制外，先检查 HTTP 状态，再检查外层 `code`。HTTP 2xx 且 `code == 0` 时读取 `data`。下文的返回值均指 `data`。失败时优先按 `reason` 与 HTTP 状态处理，`msg` 用于提示。

## 3. 从开户到下载

以下 Bash 片段使用 curl 7.76+ 和 jq 1.6+，在同一个创作服务终端按顺序执行。请由密钥管理系统注入 `YL_GENERATION_TOKEN`，将 `YL_EXTERNAL_ID` 设为已授权的外部用户标识。示例使用标准输入传递鉴权头，运行时关闭命令跟踪。

```bash
set -euo pipefail
set +x
: "${YL_GENERATION_TOKEN:?缺少生成密钥}" "${YL_EXTERNAL_ID:?缺少外部用户标识}"
[[ "$YL_EXTERNAL_ID" =~ ^[A-Za-z0-9_-]{1,64}$ ]]
base="https://ai.youliangengine.com/api/partner/v1/users/$YL_EXTERNAL_ID"

yl_api() {
  printf 'Authorization: Bearer %s\n' "$YL_GENERATION_TOKEN" |
    curl --silent --show-error --fail-with-body --connect-timeout 10 --max-time 120 \
      --header @- "$@"
}
yl_data() {
  jq -ec 'if .code == 0 then .data else error([.code,.reason,.msg] | tostring) end'
}

yl_api -X PUT "$base" | yl_data
yl_api "$base/balance" | yl_data
yl_api "$base/models" | yl_data | jq '.items[] | {kind,model,priceTiers}'
```

开户、查用户返回 `externalId`、`status`、`createdAt`。新账户从零余额开始，不继承网页同名账户的积分。模型目录包含 `items` 和 `microcreditsPerCredit`。每项提供 `kind`、`model` 和 `priceTiers`。每档价格包含 `billingMode`、`unitPriceMicrocredits`，按配置还会提供 `selector` 及输入、输出 Token 单价。以本次报价确定预扣上限。

### 3.1 选一份请求并报价

Seedream 5.5 的 `image_usage` 档通过 `imagePricing` 返回输入图单价 `inputPriceMicrocredits`、免费输入张数 `freeInputImages` 和输出像素档 `outputTiers`。按输出的宽 × 高选择首个满足上限 `maxPixels` 的档位，使用其 `unitPriceMicrocredits`，另加参考图费用。明确尺寸的单图报价可另含 `estimatedChargeMicrocredits`。自动尺寸或无法确定实际输出时按最高档预留。

Seedance 2.0 Mini 的 `token` 档按每百万输出 Token 计价。图片首帧或首尾帧不属于输入视频。报价包含用量余量，提交时仍需带上 `maxChargeMicrocredits`。成功后以账单 `chargedMicrocredits` 为准，多余冻结金额自动退回。价格变化导致原授权不足时，服务会返回 409，调用方应再次报价，不应自动放大授权。

下例默认选择图片。若要生成视频，在报价前执行 `request="$video"`。模型 ID 需与当前 `/models` 返回结果一致。

```bash
image='{"kind":"image","model":"doubao-seedream-5-5-261028","prompt":"清晨的湖畔，薄雾中一艘白色小船，写实摄影","size":"16:9","imageResolution":"2k"}'
video='{"kind":"video","model":"doubao-seedance-2-0-mini-260615","prompt":"清晨湖面薄雾流动，镜头缓慢推向一艘白色小船","size":"16:9","seconds":5,"resolution":"720p","generateAudio":true,"watermark":true}'
request="$image"

quote=$(yl_api -H 'Content-Type: application/json' -d "$request" "$base/quotes" | yl_data)
printf '%s\n' "$quote" | jq .
```

报价返回 `kind`、`model`、`billingMode` 和 `maxChargeMicrocredits`。计费模式有 `fixed_request`（按次）、`per_second`（按秒）、`token`（按用量）。报价不创建任务或冻结积分。若本次预算不足，先结束流程或由结算服务按第 5 节处理已确认的订单。

### 3.2 确认上限并提交

**执行下段会提交真实生成任务，可能消耗积分。** 请由业务系统设置本次唯一请求号 `YL_REQUEST_ID` 和已授权的最高微积分数 `YL_APPROVED_MICROCREDITS`。在发送前持久化外部用户、请求号和最终请求体，超时后用这份原文重试。

```bash
: "${YL_REQUEST_ID:?请提供本次请求号}" "${YL_APPROVED_MICROCREDITS:?请设置授权预算}"
[[ "$YL_REQUEST_ID" =~ ^[A-Za-z0-9_-]{1,96}$ ]]
[[ "$YL_APPROVED_MICROCREDITS" =~ ^[0-9]+$ ]]
cap=$(jq -er '.maxChargeMicrocredits' <<<"$quote")
[[ "$cap" =~ ^[0-9]+$ ]] && [ "$cap" -le "$YL_APPROVED_MICROCREDITS" ] ||
  { echo '报价无效或超过预算' >&2; exit 1; }
body=$(jq -c --argjson cap "$cap" '. + {maxChargeMicrocredits:$cap}' <<<"$request")

task=$(yl_api -H 'Content-Type: application/json' -H "Idempotency-Key: $YL_REQUEST_ID" \
  -d "$body" "$base/tasks" | yl_data)
task_id=$(jq -er '.taskId' <<<"$task")
printf '%s\n' "$task" | jq '{taskId,status,billingOrderId,billing}'
```

`maxChargeMicrocredits` 必填，零价也要传整数 `0`。重复提交相同用户、请求号和参数，返回原任务的当前状态。修改参数后复用已生效的请求号会返回冲突。用户主动再次生成时，重新报价并分配新请求号。

### 3.3 轮询和下载

```bash
for ((i=0; i<60; i++)); do
  task=$(yl_api "$base/tasks/$task_id" | yl_data)
  printf '%s\n' "$task" | jq '{taskId,status,progress,billingOrderId,billing,error}'
  case "$(jq -r '.status' <<<"$task")" in
    succeeded|failed|cancelled) break ;;
    queued|running) sleep 5 ;;
    *) echo '收到未知任务状态，请保留任务号排查' >&2; exit 1 ;;
  esac
done

if [[ "$(jq -r '.status' <<<"$task")" == succeeded ]]; then
  resource_id=$(jq -er '.resourceIds[0]' <<<"$task")
  yl_api --output "$resource_id.part" "$base/resources/$resource_id/content"
  mv "$resource_id.part" "$resource_id.bin"
fi
```

示例只下载第一份结果，业务系统应遍历 `resourceIds`，依据响应 `Content-Type` 识别格式。下载地址必须携带生成密钥，无需添加查询参数。由合作平台校验终端用户权限后再代理下载或转存。

任务返回 `taskId`、`kind`、`model`、`status`、`progress`、`resourceIds`、`billingOrderId`、`billing`、`createdAt`，结束后可有 `completedAt`，失败时可有 `error`。排队中为 `queued`，运行中为 `running`，终态为 `succeeded`、`failed` 或 `cancelled`。轮询窗口耗尽或产物暂不可读时保留原任务号继续查询，避免重复扣费。

需要取消时，对排队中或运行中的任务调用 `yl_api -X POST "$base/tasks/$task_id/cancel" | yl_data`。取消可能与任务完成同时发生，最终结果和费用以任务查询为准。

## 4. 生成参数与参考图

报价和提交使用同一份创作参数。每个请求生成一张图片或一条视频。除明确列出的字段外，不传渠道、模型密钥、回调地址、远程 URL 或 Base64 图片。

| 字段 | 类型 | 用途 |
| --- | --- | --- |
| `kind` | string，必填 | `image` 或 `video` |
| `model` | string，必填 | 取对应类型的 `/models` 项中的 `model` |
| `prompt` | string，必填 | 1–8000 个字符，不能全为空白或包含空字符 |
| `size` | string | 图片可选 `1:1`、`4:3`、`3:4`、`16:9`、`9:16`、`3:2`、`2:3`、`21:9`。视频可选 `adaptive`、`21:9`、`16:9`、`4:3`、`1:1`、`3:4`、`9:16` |
| `imageResolution` | string，仅图片 | `1k`、`1.5k` 或 `2k` |
| `seconds` | integer，仅视频 | 4–15 秒，还需满足所选模型和价格档限制 |
| `resolution` | string，仅视频 | Seedance 2.0 Mini 使用 `480p` 或 `720p`，仅在支持的型号上使用 `1080p` |
| `generateAudio`、`watermark` | boolean，仅视频 | 是否生成音频、是否添加水印 |
| `referenceImageIds` | string[] | 同一用户下的图片资源 ID，不可重复。图片任务最多 10 张，视频任务 1 张作首帧、2 张依次作首尾帧。省略时为纯文本生成 |
| `maxChargeMicrocredits` | integer，仅提交时必填 | 使用 `/quotes` 返回的非负整数上限 |

参考图片先上传，再将 ID 加入请求，随后从第 3.1 节的报价步骤继续。`multipart/form-data` 只允许一个 `file` 字段，支持 JPEG、PNG、WebP。响应含 `resourceId`、`mimeType`、`size`（字节）、`width`、`height`（像素）。文件大小、容量和上传频率受平台配置约束。

```bash
uploaded=$(yl_api -F 'file=@./reference.png' "$base/resources" | yl_data)
ref_id=$(jq -er '.resourceId' <<<"$uploaded")
request=$(jq -c --arg id "$ref_id" '. + {referenceImageIds:[$id]}' <<<"$video")
```

## 5. 充值与对账

**1 积分 = 1,000,000 微积分。** 所有金额字段使用整数微积分，建议用 64 位整数在账本中保存。`amountMicrocredits` 接受 1 至 1,000,000,000,000，充值进入通用余额。该接口在系统内发放积分，不发起收款，也不创建支付宝交易。

### 5.1 仅在结算服务调用

结算服务先核验支付结果和归属，根据实际订单及积分规则计算应入账数量。下段命令由结算服务单独执行，`YL_PAID_ORDER_ID`、`YL_CREDIT_AMOUNT` 和 `YL_EXTERNAL_ID` 必须来自已确认的内部订单。严禁直接采用浏览器传来的用户、交易状态或金额。

```bash
set -euo pipefail
set +x
: "${YL_RECHARGE_TOKEN:?缺少充值密钥}" "${YL_EXTERNAL_ID:?缺少外部用户标识}"
: "${YL_PAID_ORDER_ID:?缺少已确认的订单号}" "${YL_CREDIT_AMOUNT:?缺少应入账微积分数}"
[[ "$YL_EXTERNAL_ID" =~ ^[A-Za-z0-9_-]{1,64}$ ]]
[[ "$YL_PAID_ORDER_ID" =~ ^[A-Za-z0-9_-]{1,64}$ ]]
[[ "$YL_CREDIT_AMOUNT" =~ ^[1-9][0-9]{0,12}$ ]] && [ "$YL_CREDIT_AMOUNT" -le 1000000000000 ] || exit 1
url="https://ai.youliangengine.com/api/partner/v1/users/$YL_EXTERNAL_ID/recharges/$YL_PAID_ORDER_ID"
yl_credit() {
  printf 'Authorization: Bearer %s\n' "$YL_RECHARGE_TOKEN" |
    curl --silent --show-error --fail-with-body --max-time 30 --header @- "$@" "$url" |
    jq -ec 'if .code == 0 then .data else error([.code,.reason,.msg] | tostring) end'
}
payload=$(jq -nc --argjson n "$YL_CREDIT_AMOUNT" '{amountMicrocredits:$n}')
yl_credit -X PUT -H 'Content-Type: application/json' -d "$payload"
yl_credit -X GET
```

入账与查询均返回 `orderId`、`ledgerId`、`status`（`credited`）、`amountMicrocredits`、`availableAfterMicrocredits` 和 `createdAt`。回执中的余额固定为入账当时的可用余额。重复写入相同订单、用户和金额仅返回同一回执。超时先查原单，确认尚未入账且用户归属正确后，以同一订单重试。金额或归属冲突应暂停自动处理，核对原支付记录。

### 5.2 区分余额、冻结和实收

- `GET /balance` 返回通用钱包的 `availableMicrocredits` 与 `reservedMicrocredits`、图片和视频各自的 `imageAvailableMicrocredits`、`imageReservedMicrocredits`、`videoAvailableMicrocredits`、`videoReservedMicrocredits`，以及 `version`。可用余额已排除冻结部分。
- `GET /ledger?limit=20&offset=0` 按时间倒序返回 `entries`、`total`、`limit`、`offset`。`limit` 范围 1–100，`offset` 从 0 开始。按流水 `id` 去重，充值用 `orderId` 关联外部订单，消费用 `billingOrderId` 关联生成任务。
- 每条流水含 `id`、`type`、`createdAt`、`amountMicrocredits`、`availableDeltaMicrocredits`、`reservedDeltaMicrocredits`、`availableAfterMicrocredits`、`reservedAfterMicrocredits`。`recharge` 表示平台充值，`reserve`、`consume`、`refund` 分别记录冻结、消费、退回。核算余额变更使用有符号的 `Delta` 字段，直接相加每行金额会重复计算冻结与实收。

| `billing.status` | 对账处理 |
| --- | --- |
| `reserved`、`running` | `reservedMicrocredits` 和 `amountMicrocredits` 均表示本单预扣额，等待结算 |
| `settled` | `chargedMicrocredits` 为最终实收，`refundedMicrocredits` 为已退回差额 |
| `refunded` | 已退款，按 `refundedMicrocredits` 对账 |
| `uncertain` | 费用待核对，保留 `taskId` 和 `billingOrderId`，等待核对后再入账 |

任务状态和账单状态应分别保存。即使任务失败或已取消，也要核对 `billing.status`。尚无 `chargedMicrocredits` 时不能将预扣额当作实收，不能自行再次充值抵扣。

## 6. 异常处理

| HTTP 状态或 `reason` | 调用方处理 |
| --- | --- |
| 400 | 核对字段名、类型、所选模型、余额和资源归属，修正后再提交 |
| 401 · `partner_unauthorized` | 确认密钥与接口匹配，检查唯一的 Bearer 请求头 |
| 402 · `insufficient_credits` | 账户余额不足，确认充值回执后用原请求号重试 |
| 403 | 核对用户状态与服务开关。若 `reason=server_only`，检查是否从浏览器转发了不允许的请求头 |
| 404 | 核对 URL、平台及用户归属、订单或资源 ID |
| 415 · `invalid_content_type` | JSON 接口请指定 `Content-Type: application/json` |
| 409 · `partner_order_conflict` | 充值订单已用于其他金额或用户，停止重试并人工核对 |
| 409 · `idempotency_conflict` | 生成请求号已绑定其他参数，取回原始请求核对 |
| 409 · `quote_changed` | 当前价格超过授权上限，重新报价并确认预算 |
| 429 | 降低调用频率，遵循 `Retry-After`（如有）并退避 |
| 5xx 或网络中断 | 查询当前状态。充值和任务提交保留原幂等标识与请求体，禁止换号盲重试 |

排障时提供请求时间、外部业务标识、HTTP 状态、`code`、`reason` 和任务或账单编号。请移除完整请求头、密钥及含敏感内容的提示词和素材。
