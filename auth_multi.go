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

// userAuthMiddleware 多用户鉴权：
//   - XHS_USERS 配置了 "uid:token,uid2:token2" 时逐条常数时间比对，命中即绑定该 uid；
//   - AUTH_TOKEN（master token）始终有效，命中则走单用户兼容路径（uid 为空）；
//   - 两者都未配置时不鉴权（与上游行为一致）。
//
// 认证通过后 uid 注入 request context，后续所有浏览器会话按用户隔离。
func userAuthMiddleware(masterToken string) gin.HandlerFunc {
	userTokens, err := users.ParseTokens(os.Getenv(users.UsersEnv))
	if err != nil {
		logrus.Warnf("%s 存在无效条目，已跳过: %v", users.UsersEnv, err)
	}
	if len(userTokens) > 0 {
		logrus.Infof("multi-user auth enabled: %d users", len(userTokens))
	}

	master := []byte(masterToken)
	entries := make(map[string][]byte, len(userTokens))
	for token, uid := range userTokens {
		entries[uid] = []byte(token)
	}

	return func(c *gin.Context) {
		if len(entries) == 0 && masterToken == "" {
			c.Next()
			return
		}

		scheme, credentials, found := strings.Cut(c.GetHeader("Authorization"), " ")
		credentials = strings.TrimLeft(credentials, " ")
		if !found || !strings.EqualFold(scheme, "Bearer") {
			rejectAuth(c)
			return
		}

		uid, ok := resolveUser([]byte(credentials), master, entries)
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

// resolveUser 按常数时间比对定位 token 归属；master token 命中返回空 uid。
func resolveUser(cred, master []byte, entries map[string][]byte) (string, bool) {
	if len(master) > 0 && subtle.ConstantTimeCompare(cred, master) == 1 {
		return "", true
	}
	for uid, token := range entries {
		if subtle.ConstantTimeCompare(cred, token) == 1 {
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
