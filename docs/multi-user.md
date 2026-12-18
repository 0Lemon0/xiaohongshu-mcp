# 多用户模式部署指南

默认单用户模式与上游完全一致：`AUTH_TOKEN` 一个 token、全局一份 cookies。
配置 `XHS_USERS` 后进入多用户模式，每个用户各自扫码登录、各自独立的
登录态与浏览器指纹。

## 配置

```bash
# 用户与 token 映射，格式 "uid:token"，逗号分隔
XHS_USERS=alice:token-alice,bob:token-bob

# 可选：用户数据基目录（默认 "users"，即容器/进程工作目录下的 users/）
XHS_USERS_DIR=/data/users

# 可选：master token，命中它走单用户兼容路径（uid 为空，用上游默认 cookies 路径）
AUTH_TOKEN=master-token
```

约束：

- uid 只能用字母、数字、`-`、`_`（用作目录名，防路径穿越），非法条目启动时跳过并告警。
- 同一 token 只能属于一个用户，重复条目跳过。
- token 比对为常数时间，token 不出现在日志里。

## 每用户的数据

`XHS_USERS_DIR` 下每个用户一个目录，只含一个文件：

```
users/
├── alice/cookies.json
└── bob/cookies.json
```

容器部署时把基目录挂成卷即可持久化所有用户的登录态。
`delete_cookies` 工具只删除调用者自己的 cookies 文件。

## 登录流程

用户在 agent 对话中触发 `get_login_qrcode`，二维码图片（Base64）作为工具
结果返回，直接渲染在对话里；用户用小红书 App 扫码后，后台等待的浏览器会
把 cookies 存到该用户目录。同一用户重复取码会顶掉上一个待扫码会话，
不同用户互不影响。

浏览器指纹 seed：全局 `XHS_FP_SEED` 优先；未设时按 uid 派生稳定值，
同一用户每次同一套指纹。

## 客户端接入

每个用户拿自己的 token 接入同一个 MCP 端点：

```
Authorization: Bearer token-alice
```

velox 等按用户配置 MCP 凭证的 agent，给每个用户配各自的 token 即可。
