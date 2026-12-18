package users

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestValidUID(t *testing.T) {
	for _, uid := range []string{"alice", "Bob_01", "u-1"} {
		assert.True(t, ValidUID(uid), uid)
	}
	for _, uid := range []string{"", "../etc", "a/b", "a b", "a:b", "中国"} {
		assert.False(t, ValidUID(uid), uid)
	}
}

func TestParseTokens(t *testing.T) {
	t.Run("空输入", func(t *testing.T) {
		m, err := ParseTokens("")
		assert.NoError(t, err)
		assert.Empty(t, m)
	})

	t.Run("正常解析", func(t *testing.T) {
		m, err := ParseTokens("alice:tokenA, bob:tokenB")
		assert.NoError(t, err)
		assert.Equal(t, map[string]string{"tokenA": "alice", "tokenB": "bob"}, m)
	})

	t.Run("无效条目跳过但不出错整体", func(t *testing.T) {
		m, err := ParseTokens("alice:tokenA,../evil:tokenX,bad-entry,a/b:c")
		assert.Error(t, err)
		assert.Equal(t, map[string]string{"tokenA": "alice"}, m)
	})

	t.Run("重复 token 拒绝", func(t *testing.T) {
		m, err := ParseTokens("alice:tok,bob:tok")
		assert.Error(t, err)
		assert.Len(t, m, 1)
	})
}

func TestCookiePath(t *testing.T) {
	t.Run("默认基目录", func(t *testing.T) {
		t.Setenv("XHS_USERS_DIR", "")
		assert.Equal(t, filepath.Join("users", "alice", "cookies.json"), CookiePath("alice"))
	})

	t.Run("自定义基目录", func(t *testing.T) {
		t.Setenv("XHS_USERS_DIR", "/data/users")
		assert.Equal(t, "/data/users/alice/cookies.json", CookiePath("alice"))
	})
}

func TestFingerprintSeed(t *testing.T) {
	assert.Zero(t, FingerprintSeed(""))
	assert.Positive(t, FingerprintSeed("alice"))
	assert.Equal(t, FingerprintSeed("alice"), FingerprintSeed("alice"), "同一 uid 必须稳定")
	assert.NotEqual(t, FingerprintSeed("alice"), FingerprintSeed("bob"))
}

func TestContextRoundTrip(t *testing.T) {
	assert.Empty(t, FromContext(nil))
	assert.Empty(t, FromContext(context.Background()))

	ctx := WithUser(context.Background(), "alice")
	assert.Equal(t, "alice", FromContext(ctx))
}

func TestSignedToken(t *testing.T) {
	secret := "s3cret"

	t.Run("签发与校验往返", func(t *testing.T) {
		tok := MintSignedToken(secret, "alice", 0)
		uid, ok := ParseSignedToken(secret, tok)
		assert.True(t, ok)
		assert.Equal(t, "alice", uid)
	})

	t.Run("TTL 过期拒绝", func(t *testing.T) {
		tok := MintSignedToken(secret, "alice", -time.Second)
		_, ok := ParseSignedToken(secret, tok)
		assert.False(t, ok)
	})

	t.Run("签名错误拒绝", func(t *testing.T) {
		_, ok := ParseSignedToken(secret, "alice:0:deadbeef")
		assert.False(t, ok)
	})

	t.Run("密钥不同拒绝", func(t *testing.T) {
		tok := MintSignedToken(secret, "alice", 0)
		_, ok := ParseSignedToken("other", tok)
		assert.False(t, ok)
	})

	t.Run("空密钥不启用", func(t *testing.T) {
		tok := MintSignedToken(secret, "alice", 0)
		_, ok := ParseSignedToken("", tok)
		assert.False(t, ok)
	})

	t.Run("非法 uid 拒绝", func(t *testing.T) {
		tok := MintSignedToken(secret, "../evil", 0)
		_, ok := ParseSignedToken(secret, tok)
		assert.False(t, ok)
	})
}
