# 多用户模式部署指南

默认单用户模式与上游完全一致：`AUTH_TOKEN` 一个 token、全局一份 cookies。
多用户模式下每个用户各自扫码登录、各自独立的登录态与浏览器指纹。

## 两种多用户配置（可同时启用）

### A. 动态签名 token（推荐，登录态绑定完全由业务侧管理）

MCP 只持一个签名密钥，**零用户配置**。业务系统（如 velox）给每个用户
签发并保管 token，签进用户记录：

```bash
XHS_TOKEN_SECRET=<随机密钥，与业务侧共享>
```

token 格式 `uid:expiry:hmac_hex`，hmac-sha256 覆盖 `uid:expiry`，
expiry 为 unix 秒（0 = 永久）。签发参考（Python）：

```python
import hmac, hashlib, time

def mint(secret: str, uid: str, ttl: int = 0) -> str:
    exp = int(time.time() + ttl) if ttl > 0 else 0
    msg = f"{uid}:{exp}"
    sig = hmac.new(secret.encode(), msg.encode(), hashlib.sha256).hexdigest()
    return f"{uid}:{exp}:{sig}"
```

uid 只能含字母、数字、`-`、`_`。加用户 = 业务侧签个新 token，MCP 什么都不用改。

### B. 静态用户表

```bash
XHS_USERS=alice:token-alice,bob:token-bob
```

同一 token 只能属于一个用户；`AUTH_TOKEN`（若设置）作为 master token
走单用户兼容路径。三种模式可并存，按签名 token → 静态表 → master 顺序匹配。

## 每用户的数据

`XHS_USERS_DIR`（默认 "users"）下每个用户一个目录，只含一个文件：

```
users/
├── alice/cookies.json
└── bob/cookies.json
```

容器部署时把基目录挂成卷即可持久化所有用户的登录态。
`delete_cookies` 工具只删除调用者自己的 cookies 文件。

## 登录流程与二维码短引用

用户在 agent 对话中触发 `get_login_qrcode`，工具结果包含：

1. 图片内容块（能渲染的客户端直接显示）
2. 文本块：**8 字符 qr_id** 短引用 + 截止时间

业务侧的推送工具只需接收 qr_id（模型抄 8 个字符不会出错），后端带
该用户的 Bearer token 取回图片：

```
GET /api/v1/login/qr/{qr_id}
Authorization: Bearer <该用户的 token>
→ image/png（5 分钟内有效，新取码顶掉旧码）
```

取回 PNG 后自行转 data URL 展示。同一用户重复取码会顶掉上一个待扫码
会话，不同用户互不影响。扫码成功后 cookies 存入该用户目录，之后该
用户的所有工具调用自动携带登录态。

浏览器指纹 seed：全局 `XHS_FP_SEED` 优先；未设时优先沿用该用户
cookies 文件里已绑定的 seed（保持登录会话指纹一致），没有才由 uid 派生。

## 客户端接入

每个用户拿自己的 token 接入同一个 MCP 端点：

```
Authorization: Bearer alice:1734440000:9f2a...
```

velox 等按用户配置 MCP 凭证的 agent，把签名 token 存进用户记录即可。
