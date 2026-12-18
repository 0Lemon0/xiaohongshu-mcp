package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/xpzouying/xiaohongshu-mcp/users"
)

// TestHasSavedLogin 钉住本地登录态检查语义：文件存在 + since 时间下限。
func TestHasSavedLogin(t *testing.T) {
	t.Setenv("XHS_USERS_DIR", t.TempDir())
	ctx := users.WithUser(context.Background(), "alice")
	s := NewXiaohongshuService()

	assert.False(t, s.HasSavedLogin(ctx, time.Time{}), "无文件应未保存")

	path := users.CookiePath("alice")
	assert.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	assert.NoError(t, os.WriteFile(path, []byte("{}"), 0644))

	assert.True(t, s.HasSavedLogin(ctx, time.Time{}), "文件存在即已保存")
	assert.False(t, s.HasSavedLogin(ctx, time.Now().Add(time.Hour)), "晚于文件保存时间的 since 应判未保存")
	assert.True(t, s.HasSavedLogin(ctx, time.Now().Add(-time.Hour)), "早于文件保存时间的 since 应判已保存")
}
