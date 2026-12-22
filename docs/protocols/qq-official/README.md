# QQ 官方机器人 / IRC

`qqofficial` 使用 QQ 开放平台的 AppID / AppSecret 直接接入群聊，通过 HTTP 和 WebSocket 收发消息，无需 NapCat、普通 QQ 登录或官方 SDK。可与现有 `onebot` 账号并存。

## 启动

使用 Go 1.26+，在仓库根目录构建：

```sh
go build -tags goolm -o matterbridge .
cp docs/protocols/qq-official/matterbridge.example.toml matterbridge.toml
# 编辑 AppID、AppSecret、群 openid 和 IRC 设置。
./matterbridge -conf matterbridge.toml
```

默认构建包含官方协议；`go build -tags goolm,noqqofficial` 可排除它。完整配置见 [IRC + QQ 示例](matterbridge.example.toml)。

先在 [QQ 开放平台](https://bot.q.qq.com/open) 创建机器人，取得 AppID / AppSecret，并邀请它进入目标群。普通聊天双向转发需要群主开启「获取群内全部消息」和「机器人主动在群聊内发言」。身份、入群范围及审核要求以平台管理端为准。

`channel` 使用 **group_openid**，不是普通 QQ 群号。机器人入群或收到未配置群的消息时，日志会打印 `group_openid`，据此填写配置后重启。想先发现群标识，可保留示例中的占位频道启动并向机器人发消息；这些未配置群的内容只用于发现标识，不会被转发。

Ergo 的 `UseRelayMsg=true` 需要机器人获得频道 `+o` 或相应服务端权限，例如 `/MODE #qq +o matterbridge`。虚拟昵称沿用现有 IRC 配置，反向提及通过实际见过的昵称身份映射完成。

## 配置项

| 设置 | 含义 |
| --- | --- |
| `AppID`、`AppSecret` | 必填，官方机器人的凭据 |
| `Sandbox` | 默认 `false`；使用官方沙箱 API，Token 仍向统一凭据接口获取 |
| `UseMarkdown` | 默认 `false`；关闭时发送普通文字与原生富媒体图片，提及保留为文字；设为 `true` 启用 Markdown 图文和原生提及，需 QQ 客户端支持 |
| `RemoteNickFormat` | 沿用 matterbridge 的昵称前缀格式 |
| `PreserveThreading` | 默认 `true`；支持原生引用；关闭 Markdown 时始终保留文字摘要，便于无法展示引用框的旧版 QQ 阅读 |
| `AllowMention` | `UseMarkdown=true` 时有效；默认 `["users"]`，`[]` 关闭，加入 `"everyone"` 允许 @全体成员，仍受平台权限和额度限制 |
| `PassiveReplyLimit` | 默认 `5`，可设 `50`；只有开发者在目标群是群主或管理员时才有较高额度，不能用机器人自身的角色推断 |
| `SendTimeout` | 一次发送连同上传最长等待秒数，默认 `90` |
| `CheckGroupState` | 默认 `false`；开启后加入配置频道时尝试查询机器人群内状态，失败不阻断桥接 |
| `RenderedForwardCopies` | 默认 `1`，保留原始记录；平台确认将整份文本聊天记录重复下发两次时可设 `2`，只合并整组匹配的重复副本 |
| `EventDumpDirectory` | 可选的本地诊断目录；仅调试日志启用时保存最多 8 份聊天记录/引用事件样本，移除认证字段，文件权限 `0600` |
| `EventDumpAllMessages` | 默认 `false`；配合 `EventDumpDirectory` 和 `-debug`，保存配置群的普通消息、回复及重复下发事件，最多 64 份；保留未知正文字段和网关事件标识、序号 |
| `APIURL`、`TokenURL`、`GatewayURL` | 可选，供本地模拟或兼容接入使用；生产环境通常留空 |

可用 `MATTERBRIDGE_QQOFFICIAL_QQ_APPSECRET` 环境变量覆盖示例账号的密钥。一个账号可以配置多个群，路由、过滤、方向和多网关订阅沿用 matterbridge。配置修改后重启。

旧版 QQ 客户端可能无法展示 Markdown 消息，默认关闭这项特性。在 `[qqofficial.qq]` 下设 `UseMarkdown=true` 可恢复 Markdown 图文和原生提及。关闭时图片仍通过官方富媒体接口发送，仅有图片附件时正文随第一张图片发送，后续图片按顺序单独发送；引用在正文中保留 `[回复 昵称：原文摘要]`，有有效索引时仍附带原生引用字段。QQ → IRC 接收不受此开关影响。

主动消息受平台限额约束：认证 bot 60 条/分钟、未认证 30 条/分钟，每群 20 条/分钟、1000 条/天。桥接优先使用目标群最近有效的被动回复上下文：消息发送后 60 分钟内有效，每条消息默认最多 5 次；符合条件可配置 50 次。被动上下文耗尽后尝试主动发送，权限或限额拒绝会作为发送错误报告，不会无限重试。

## 消息功能

| 输入 | 转发形式 |
| --- | --- |
| 普通群消息、@机器人消息 | 群内昵称优先，其次用户名；保留消息 ID、成员 openid 和实际头像 |
| 文本、Unicode、IRC `/me` | 文本；动作带 `*` 前缀 |
| 包含换行的正文 | `UseMarkdown=true` 时按 Markdown 发送，保留正文格式；昵称和文字引用前缀单独成行 |
| `@群内昵称` / `@用户名` | 默认保留文字；启用 Markdown 后按目标群已见事件中的名字匹配，唯一匹配时发送原生提及 |
| IRC `@虚拟昵称` 或行首 `虚拟昵称:` | 默认按目标群已见身份转为 `@群内昵称` 文字；启用 Markdown 后发送原生提及 |
| IRC `@{member_openid}` | 启用 Markdown 且允许用户提及时，直接按指定成员 openid 发送原生提及，无需昵称缓存 |
| QQ 原生 @机器人 | 可用 IRC 的 `ReverseMention` / `BotMentionTarget` 提醒固定 IRC nick |
| QQ / IRCv3 回复 | 沿用按账号、群隔离的 gateway 映射，并转换官方 `REFIDX_` 引用索引；关闭 Markdown 时始终附带文字引用摘要 |
| 已有数据的 PNG/JPEG/GIF/WebP 图片，单张不超过 10 MiB | 默认上传为原生图片；启用 Markdown 后上传官方素材，按实际像素填写宽高，正文和多张图片组合为一条 Markdown，成功后清理素材 |
| 其他已有数据的附件 | 上传为群文件；5 MiB 以内直传，更大文件分片上传，平台上限 200 MiB |
| 只有 URL 的附件 | 文件说明和可用 HTTP(S) 链接，不自动下载 |
| QQ 图片、语音、视频、文件 | 可读标记和事件提供的 URL；语音优先使用事件的 WAV 链接 |
| 事件内聊天记录（`message_type=102`） | 有界展开已下发的嵌套内容，生成 `qq_forward.md` 附件；发送者为一级标题，正文为内容，图片和动图为 Markdown 图片链接 |

直接按 QQ 号提及不受支持；官方成员 openid 无法自动还原成 QQ 号。名字缺失、重名、未见过或目标群不一致时保留文字。正文、用户名、引用、文件名中手写的官方标签和 CQ 代码不会被当成原生操作执行。

已知成员 openid 时，可在 IRC 正文中输入 `@{7A3B9C1D5E2F4A6B8C0D1E3F5A7B9C2D} 看一下`（示例 ID，请替换为目标成员的实际值）。需开启 `UseMarkdown=true`，且 `AllowMention` 包含 `"users"`（默认允许）。必须使用当前机器人在目标群取得的 `member_openid`；此语法无需该成员在本次启动后发言，成员是否有效由 QQ API 校验。括号内允许 1–128 个英文字母、数字、`_` 或 `-`，`all` 为保留值，`@{all}` 保留文字；@全体成员继续使用 `@all` 或 `@全体成员`。前后边界沿用昵称提及的空白或标点规则，URL、CQ 代码、用户名、引用及附件说明中的该写法保留文字。此功能只绕过昵称缓存，冷启动发送仍需群内允许机器人主动发言。

官方 [文本交互](https://bot.q.qq.com/wiki/develop/api-v2/server-inter/message/trans/text-chain.html) 仅支持在 Markdown 群消息中原生提及单个成员。`UseMarkdown=false` 下的 `@昵称` 是普通文字，不会触发提及提醒。旧版 QQ 可能不展示原生引用框，因此默认模式始终保留可读摘要。

IRC 上传链接下载沿用已有 `MediaLinkToken` 等设置；此协议只上传来源 bridge 提供的 `FileInfo.Data`，无需共享文件目录。附件上传失败时保留可用链接；只有本地数据而没有 URL 时无法提供下载链接。素材格式/配额不满足时也会采用此回退。Markdown 图片发送被平台明确判定为转存失败时尝试文字链接回退；网络超时或回执丢失不重发，以免重复消息。

IRC 发图需先在 IRC 账号配置下载 token 和允许的图片域名，再发送 `[token](图片URL)`；普通 URL 作为文字转发。配置和标记语法见 [IRC 上传链接转附件](../onebot/README.md#irc-上传链接转附件)。

本地文件可在 `[irc.local]` 配置 `MediaUploadPath="/srv/matterbridge/upload"`，再发送 `[](media://xxxx/1.png)`，读取 `/srv/matterbridge/upload/xxxx/1.png` 后通过同一上传流程发送到 QQ，无需 HTTP 服务或下载 token。可用 `[:文件名](media://xxxx/1.png)` 指定附件名称；建议用 `MediaLinkAccounts` 限制 Ergo 登录账号。目录必须由 matterbridge 进程可读，容器部署时挂载到该进程所在容器。本地模式默认关闭，沿用文件大小、黑名单及来源频道限制，只读取目录内普通文件。读取失败保留本地引用；上传失败显示 `[文件上传失败] media://xxxx/1.png`，该引用不是公开下载链接。详细规则见 [MediaUploadPath](../irc/settings.md#mediauploadpath)。

多张原生图片、群文件的说明和文件卡片可能是多条消息，返回给 gateway 的 ID 为首条成功消息。后续发送失败会报告错误，不会把已经成功的部分重新发送。未拿到消息 ID（包括等待审核的响应）不会被报告为已完成发送。

## 可靠性与范围

Token 提前刷新，401 刷新后重试一次。WebSocket 使用 QQ 的应用层心跳，断线按 1–60 秒退避；可恢复会话时携带最后已接收入队的序号 Resume。入站队列上限 256 条，满时断开并尝试恢复会话，不直接丢弃该事件。平台无法恢复会话时仍可能有消息缺口，没有持久化离线补发。

按群和消息 ID 在内存中去重，最多 4096 条、有效期 60 分钟；消息/引用及成员信息缓存各最多 4096 条。每个群保留最近 20 个被动上下文。重启或缓存淘汰后，名字和引用可能采用文字回退。**机器人作者的群消息不转发**，避免尚未取得机器人群内身份或发送回执时发生自身回显循环。

重复下发的消息仍会补记有效引用索引，保留同一消息的旧索引映射，不重复转发正文。机器人消息也会保留索引，以接住先于 HTTP 发送回执到达的自身回显，正文仍不转发。引用索引缓存未命中时，桥接会在仍保留的同群消息记录中查找；仍未找到则采用文字引用回退，不按正文匹配父消息。

启动时添加 `-debug` 启用引用诊断日志。`QQ official incoming message indexed` 记录群 openid、本消息 ID、`message_reference_index`（本消息的 `msg_idx`）、`reply_reference_index`（引用的 `ref_msg_idx`）、`parent_message_id` 和缓存条目数量。`QQ official reply reference lookup` 还记录引用元素的索引、作者 ID、类型、正文长度及附件/嵌套元素数量，不打印认证字段。`reference_lookup` 为 `index`（索引命中）、`record`（从消息记录恢复）或 `missing`（未找到）。索引更新和 HTTP 发送回执也记录消息 ID 与引用索引，便于追踪重放及自身回显导致的索引变化。

对比完整原消息和回复事件时，在 `[qqofficial.qq]` 下配置以下两项，并使用 `./matterbridge -debug -conf matterbridge.toml` 启动：

```toml
EventDumpDirectory = "/tmp/qq-reply-events"
EventDumpAllMessages = true
```

从新目录开始抓取，在 QQ 发一条消息后引用回复它，直到复现文字回退。目录中的 `qq-event-*.json` 保留 WebSocket 事件的 `op/s/t/id/d`，包括未被当前结构体识别的 `d` 字段；认证字段会移除。只抓取配置群，达到 64 份后停止保存，不自动删除旧样本。按 `d.id`、`d.timestamp` 和正文找到原消息/回复两份 JSON，比较 `d.message_scene.ext`、`d.msg_elements` 及其他消息标识；复现后关闭抓取开关。

官方字段说明见 [群普通消息](https://bot.q.qq.com/wiki/develop/api-v2/autogen/event/group_message_create.html) 和 [发送群聊消息](https://bot.q.qq.com/wiki/develop/api-v2/autogen/api/v2_groups_group_openid_messages.post.html)。文档说明引用索引来自 `message_scene.ext.msg_idx` 或发送回执的 `ext_info.ref_idx`，当前群消息接收/发送页面未说明不同 `REFIDX` 之间的转换规则。

聊天记录支持事件的 `msg_elements`，以及 `message_type=102` 仅在 `content` 中提供的 `[群聊的聊天记录]` 或 `[名字的聊天记录]` 文本格式；生成一个 `qq_forward.md` 附件，按顺序保留作者、正文和附件链接。每条记录以 `# 发送者` 开头；文本格式中的嵌套合并转发按层级使用 `## 发送者`、`### 发送者` 等子标题（最多六级标题），读取各条内部消息实际提供的发送者，引用消息保留原文。图片和动图使用 `![文件名](原始URL)`，其他附件使用 `[文件名](原始URL)`，不下载或转存记录中的图片。最多展开 8 层、200 个节点及约 128 KiB 正文，达到限制时显示截断说明。作者未提供时显示「未知作者」，嵌套转发仅有摘要时明确提示未提供内部记录，不查询缺失记录。此行为不受 `UseMarkdown` 影响。

IRC 通过现有媒体服务器发送 Markdown 文件下载链接。需在 `[general]` 配置 `MediaDownloadPath` 和 `MediaServerDownload`，预先创建可写目录，并由 HTTP 服务提供该目录的下载访问；示例配置已包含这两项。未配置媒体服务器时，IRC 会提示无法分享文件。OneBot 的 [IRC 合并转发临时频道](../onebot/README.md#irc-合并转发临时频道) 沿用原有行为。

平台把完整聊天记录重复下发两份时可设 `RenderedForwardCopies=2`。仅合并整组匹配的副本，比较同一 QQ 媒体资源时忽略变化的 `rkey`；默认保留全部记录，避免误删正常重复消息。

此版本专注 QQ 群与 IRC。不包含单聊、QQ 频道、管理操作、菜单、流式回复、撤回/编辑同步和旧群消息补取。接口依据 [当前官方文档](https://bot.q.qq.com/wiki/develop/api-v2/)。

## 验证

```sh
go test -race ./bridge/qqofficial ./bridge/irc
go test -tags goolm ./...
go test -tags goolm,noqqofficial ./gateway/bridgemap
go vet -tags goolm ./...
bash bridge/onebot/test-e2e.sh
```

官方客户端测试使用本地 REST / WebSocket 模拟器，验证默认普通文字、原生图片和显式启用的 Markdown 路径。Ergo 端到端用例复用现有 OneBot 测试驱动和实际 matterbridge 可执行文件，分别验证默认关闭与启用 Markdown 的文本、RELAYMSG 提及、双向引用及聊天记录 Markdown 文件下载；不会向真实 QQ 发送消息。

`TestQQOfficialMultiline` 在普通文字和 Markdown 模式下验证 IRC／QQ 双向多行消息、空行、中文长行续接、服务器字节数和行数限制，以及首批和后续批次的引用映射。覆盖 `MessageSplit` 开关、较大的 `MessageLength` 设置、RELAYMSG 回退和回声过滤，详见 [IRC multiline 支持](../irc/README.md#are-multiline-messages-supported-on-ergo)。
