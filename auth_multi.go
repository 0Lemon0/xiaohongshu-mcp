package main

import (
	"context"
	"crypto/subtle"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/sirupsen/logrus"
	"github.com/xpzouying/xiaohongshu-mcp/cookies"
	"github.com/xpzouying/xiaohongshu-mcp/users"
)

// userAuthMiddleware 多用户鉴权，按优先级：
//  1. XHS_TOKEN_SECRET 模式：校验业务侧签发的 "uid:expiry:hmac" token，
//     无需静态用户表——业务系统（如 velox）给每个用户签发并保管 token，
//     MCP 侧只持密钥，加用户不需要改任何配置；
//  2. XHS_USERS 静态模式："uid:token,uid2:token2" 逐条常数时间比对；
//  3. AUTH_TOKEN（master token）：走单用户兼容路径（uid 为空）；
//  4. 都未配置时不鉴权（与上游行为一致）。
//
// 认证通过后 uid 注入 request context，后续所有浏览器会话按用户隔离。
func userAuthMiddleware(masterToken string) gin.HandlerFunc {
	userTokens, err := users.ParseTokens(os.Getenv(users.UsersEnv))
	if err != nil {
		logrus.Warnf("%s 存在无效条目，已跳过: %v", users.UsersEnv, err)
	}
	tokenSecret := os.Getenv(users.TokenSecretEnv)
	if tokenSecret != "" {
		logrus.Infof("dynamic signed-token auth enabled (%s)", users.TokenSecretEnv)
	} else if len(userTokens) > 0 {
		logrus.Infof("multi-user auth enabled: %d users", len(userTokens))
	}

	master := []byte(masterToken)
	entries := make(map[string][]byte, len(userTokens))
	for token, uid := range userTokens {
		entries[uid] = []byte(token)
	}

	return func(c *gin.Context) {
		if tokenSecret == "" && len(entries) == 0 && masterToken == "" {
			c.Next()
			return
		}

		scheme, credentials, found := strings.Cut(c.GetHeader("Authorization"), " ")
		credentials = strings.TrimLeft(credentials, " ")
		if !found || !strings.EqualFold(scheme, "Bearer") {
			rejectAuth(c)
			return
		}

		uid, ok := resolveUser(credentials, tokenSecret, master, entries)
		if !ok {
			rejectAuth(c)
			return
		}

		if uid != "" {
			// 换掉底层 request 的 context，让 gin API 和被 wrap 的 MCP handler
			// 都能从 ctx 里读到 uid。
			c.Request = c.Request.WithContext(users.WithUser(c.Request.Context(), uid))
			logrus.Debugf("request bound to user %q", uid)
		}
		c.Next()
	}
}

// resolveUser 定位 token 归属：签名 token → 静态表 → master token。
func resolveUser(cred, tokenSecret string, master []byte, entries map[string][]byte) (string, bool) {
	if uid, ok := users.ParseSignedToken(tokenSecret, cred); ok {
		return uid, true
	}
	if len(master) > 0 && subtle.ConstantTimeCompare([]byte(cred), master) == 1 {
		return "", true
	}
	for uid, token := range entries {
		if subtle.ConstantTimeCompare([]byte(cred), token) == 1 {
			return uid, true
		}
	}
	return "", false
}

func rejectAuth(c *gin.Context) {
	c.Header("WWW-Authenticate", "Bearer")
	respondError(c, http.StatusUnauthorized, "UNAUTHORIZED", "未授权", nil)
	c.Abort()
}

// cookiePathFor 按 ctx 里的 uid 解析 cookies 路径；空 uid 走上游默认路径。
func cookiePathFor(ctx context.Context) string {
	if uid := users.FromContext(ctx); uid != "" {
		return users.CookiePath(uid)
	}
	return cookies.GetCookiesFilePath()
}
