# LightDeploy MCP 接入指南

LightDeploy Server 在现有 `31003` 端口提供 `/mcp`，使用 **Streamable HTTP**（JSON 响应），客户端通过 `Authorization: Bearer <Token>` 鉴权。升级 Server 即可，无需升级部署目标上的 Agent。

## 1. 启用 MCP

| Server 环境变量 | 作用 |
| --- | --- |
| `LIGHTDEPLOY_MCP_TOKEN` | 设置后启用 `/mcp`。未设置时 MCP 返回 `404`。建议使用至少 32 字节的随机 Token。 |
| `LIGHTDEPLOY_MCP_ENABLE_DEPLOY` | 设为 `true` 后额外提供发布和任务日志工具。默认只有查询工具。 |

交互模式下，可在 PowerShell 生成 Token 并启动新版 Server：

```powershell
$bytes = [byte[]]::new(32)
$rng = [System.Security.Cryptography.RandomNumberGenerator]::Create()
$rng.GetBytes($bytes)
$rng.Dispose()
$env:LIGHTDEPLOY_MCP_TOKEN = [Convert]::ToBase64String($bytes)
# 需要 MCP 发布时，再执行下一行：
# $env:LIGHTDEPLOY_MCP_ENABLE_DEPLOY = 'true'
.\build\bin\server\server.exe
```

如果 Server 已注册为 `LightDeployServerV2` Windows 服务，在管理员 PowerShell 中将变量写入该服务的环境配置，并重启服务。下面的示例保留该服务已有的其他环境变量；运行前先将 Token 载入当前 PowerShell 的 `LIGHTDEPLOY_MCP_TOKEN`。

```powershell
if (-not $env:LIGHTDEPLOY_MCP_TOKEN) { throw '请先设置 LIGHTDEPLOY_MCP_TOKEN' }
$key = 'HKLM:\SYSTEM\CurrentControlSet\Services\LightDeployServerV2'
$existing = (Get-ItemProperty -Path $key -Name Environment -ErrorAction SilentlyContinue).Environment
$entries = @($existing | Where-Object { $_ -and $_ -notmatch '^LIGHTDEPLOY_MCP_(TOKEN|ENABLE_DEPLOY)=' })
$entries += "LIGHTDEPLOY_MCP_TOKEN=$env:LIGHTDEPLOY_MCP_TOKEN"
$entries += 'LIGHTDEPLOY_MCP_ENABLE_DEPLOY=false' # 需要发布时改为 true
New-ItemProperty -Path $key -Name Environment -PropertyType MultiString -Value $entries -Force | Out-Null
Restart-Service -Name LightDeployServerV2
```

客户端进程也要能读取同一个 Token。本机用 `http://127.0.0.1:31003/mcp`；跨机器时使用内网 HTTPS 反向代理，保留 `/mcp`、`Authorization` 和 MCP 请求头。MCP 的鉴权只覆盖 `/mcp`，代理应只转发所需路由，不要借此将现有 Web/API 直接暴露到公网。启用发布后，该 Token 同时拥有所有已配置服务的发布权限。

## 2. OpenCode V2

在项目的 `opencode.jsonc`（或全局 `~/.config/opencode/opencode.jsonc`）中合并以下配置。将 `LIGHTDEPLOY_MCP_TOKEN` 放在 OpenCode 服务进程可读取的环境中；也可从带有该变量的终端运行 `opencode --standalone`。

```jsonc
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "lightdeploy": {
        "type": "remote",
        "url": "http://127.0.0.1:31003/mcp",
        "protocol": "legacy",
        "oauth": false,
        "headers": {
          "Authorization": "Bearer {env:LIGHTDEPLOY_MCP_TOKEN}"
        }
      }
    }
  }
}
```

在项目目录运行 `opencode mcp list`，确认 `lightdeploy` 显示 `connected`。如果服务刚启动时显示 `No MCP servers configured`，可在同一 OpenCode 会话内执行 `/reload` 后用 `/mcps` 查看，或在终端执行 `opencode reload` 后再运行 `opencode mcp list`。可在会话里输入：`用 LightDeploy MCP 的 list_services 列出 test 环境的服务。` 参见 [OpenCode MCP 文档](https://opencode.ai/docs/mcp-servers)。

## 3. Codex CLI

在能读取 `LIGHTDEPLOY_MCP_TOKEN` 的终端运行：

```powershell
codex mcp add lightdeploy --url http://127.0.0.1:31003/mcp --bearer-token-env-var LIGHTDEPLOY_MCP_TOKEN
codex mcp list
```

也可直接在 `~/.codex/config.toml`（设置了 `CODEX_HOME` 时为该目录下的 `config.toml`）中合并：

```toml
[mcp_servers.lightdeploy]
url = "http://127.0.0.1:31003/mcp"
bearer_token_env_var = "LIGHTDEPLOY_MCP_TOKEN"
```

启动 Codex 后，在会话中用 `/mcp` 查看工具，或让 Codex 调用 `list_services`。`codex mcp list` 只检查本地注册配置。参见 [Codex MCP 文档](https://developers.openai.com/codex/mcp)。

## 4. 其他客户端和排错

在支持 Streamable HTTP 的客户端中选择远程连接，填入完整 `/mcp` URL，并配置 `Authorization: Bearer <Token>`。使用支持自定义请求头的本机客户端、CLI 或服务端代理；带浏览器 `Origin` 的请求会返回 `403`。

用 PowerShell 直接验证协议握手：

```powershell
$headers = @{
  Authorization = "Bearer $env:LIGHTDEPLOY_MCP_TOKEN"
  Accept = 'application/json, text/event-stream'
}
$body = '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"manual-check","version":"1"}}}'
Invoke-RestMethod -Method Post -Uri 'http://127.0.0.1:31003/mcp' -Headers $headers -ContentType 'application/json' -Body $body
```

成功响应包含 `result.serverInfo.name: lightdeploy`。`404` 时检查 Server 版本、路径及服务进程环境变量；`401` 时检查两端 Token 是否一致、反向代理是否转发认证头。直接通过浏览器地址栏访问或用 GET 探测不会完成 MCP 握手；带正确 Token 的 GET 返回 `405`。部署工具未显示时，检查 `LIGHTDEPLOY_MCP_ENABLE_DEPLOY` 是否为 `true`。

## 5. 工具和发布流程

| 工具 | 参数 | 用途 |
| --- | --- | --- |
| `list_services` | 可选 `environment`、`limit`、`offset` | 查询服务，获取服务 ID。 |
| `list_targets` | `serviceId`；可选 `limit`、`offset` | 查询服务的部署目标，获取目标 ID。 |
| `get_service_status` | `serviceId`；可选 `limit`、`offset` | 向对应的目标 Agent 查询服务状态。 |
| `list_deploy_history` | `serviceId`；可选 `limit`、`offset` | 按时间倒序查询成功发布记录。 |
| `deploy_service` | `serviceId`、`targetIds`、`confirm`；可选 `comment`、`sendWecomNotify` | 固定使用快速发布模式，仅更新变化的文件，立即返回任务 ID。 |
| `get_deploy_task` | `taskId`；可选 `after` | 查询该 MCP 发布任务的状态及日志。 |

列表默认 20 条、最多 100 条。收到 `nextOffset` 时，将它作为下一页的 `offset`。查询字段中不包含配置的密钥和部署路径。

发布前先用 `list_services` 和 `list_targets` 核对环境、服务与目标。人工确认后才能传 `confirm: true`，例如：

```json
{"serviceId": 12, "targetIds": [34, 35], "confirm": true, "comment": "发布 v1.2.3"}
```

MCP 不接受 `useFastMode` 参数。`sendWecomNotify` 默认为 `true`；若该服务配置了企业微信机器人 Webhook，就会发送发布结果。传 `"sendWecomNotify": false` 可跳过本次通知。

拿到 `taskId` 后调用 `get_deploy_task`，将返回的 `nextAfter` 作为下次的 `after`。每次最多返回 20 条日志，`hasMore` 为 `true` 时继续翻页。`running` 表示仍在执行；`succeeded` 表示发布和历史保存均已完成；`history_failed` 表示目标已更新，但历史保存失败；`failed` 时部分目标可能已经更新，先核对目标状态再决定是否重试。日志最多保留最近 256 条，`truncated` 表示较早的日志已经滚动删除。已结束任务保留最多一小时（达到任务容量时可能提前淘汰），Server 重启后无法通过任务 ID 查询。客户端断开不会取消已提交的发布。
