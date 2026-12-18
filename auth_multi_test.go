package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/xpzouying/xiaohongshu-mcp/users"
)

// newMultiUserTestRouter 构造带多用户鉴权的测试路由，把请求实际看到的 uid 回显出来。
func newMultiUserTestRouter(masterToken string) (*gin.Engine, *string) {
	gin.SetMode(gin.TestMode)
	seen := ""
	router := gin.New()
	router.Use(userAuthMiddleware(masterToken))
	router.GET("/protected", func(c *gin.Context) {
		seen = users.FromContext(c.Request.Context())
		c.Status(http.StatusNoContent)
	})
	return router, &seen
}

func TestUserAuthMiddleware(t *testing.T) {
	t.Run("未配置任何 token 时不鉴权", func(t *testing.T) {
		t.Setenv(users.UsersEnv, "")
		router, seen := newMultiUserTestRouter("")

		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/protected", nil))

		assert.Equal(t, http.StatusNoContent, recorder.Code)
		assert.Empty(t, *seen)
	})

	t.Run("用户 token 命中并绑定 uid", func(t *testing.T) {
		t.Setenv(users.UsersEnv, "alice:tokA,bob:tokB")
		router, seen := newMultiUserTestRouter("master")

		for _, tt := range []struct{ auth, wantUID string }{
			{"Bearer tokA", "alice"},
			{"Bearer tokB", "bob"},
			// master token 走单用户兼容路径：uid 为空
			{"Bearer master", ""},
		} {
			request := httptest.NewRequest(http.MethodGet, "/protected", nil)
			request.Header.Set("Authorization", tt.auth)
			recorder := httptest.NewRecorder()

			router.ServeHTTP(recorder, request)
			assert.Equal(t, http.StatusNoContent, recorder.Code, tt.auth)
			assert.Equal(t, tt.wantUID, *seen, tt.auth)
		}
	})

	t.Run("错误 token 拒绝", func(t *testing.T) {
		t.Setenv(users.UsersEnv, "alice:tokA")
		router, _ := newMultiUserTestRouter("")

		request := httptest.NewRequest(http.MethodGet, "/protected", nil)
		request.Header.Set("Authorization", "Bearer wrong")
		recorder := httptest.NewRecorder()

		router.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusUnauthorized, recorder.Code)
		assert.Equal(t, "Bearer", recorder.Header().Get("WWW-Authenticate"))
	})

	t.Run("只配 master token 时兼容单用户", func(t *testing.T) {
		t.Setenv(users.UsersEnv, "")
		router, seen := newMultiUserTestRouter("secret-token")

		request := httptest.NewRequest(http.MethodGet, "/protected", nil)
		request.Header.Set("Authorization", "Bearer secret-token")
		recorder := httptest.NewRecorder()

		router.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusNoContent, recorder.Code)
		assert.Empty(t, *seen)
	})
}

func TestCookiePathFor(t *testing.T) {
	t.Setenv("XHS_USERS_DIR", "")
	t.Setenv("COOKIES_PATH", "")

	assert.Equal(t, "users/alice/cookies.json", cookiePathFor(users.WithUser(context.Background(), "alice")))
	// 空 uid 走上游默认路径（当前目录 cookies.json）
	assert.Equal(t, "cookies.json", cookiePathFor(context.Background()))
}
