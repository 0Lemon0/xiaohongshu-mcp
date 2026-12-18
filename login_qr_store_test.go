package main

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestLoginQRStore 钉住二维码短引用的语义：uid 绑定、新码顶旧码、过期失效。
func TestLoginQRStore(t *testing.T) {
	s := newLoginQRStore()
	dataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("fake-png"))

	t.Run("存取往返", func(t *testing.T) {
		qrID, err := s.set("alice", dataURL)
		assert.NoError(t, err)
		assert.Len(t, qrID, 8)

		png, ok := s.get("alice", qrID)
		assert.True(t, ok)
		assert.Equal(t, []byte("fake-png"), png)
	})

	t.Run("其他 uid 取不到", func(t *testing.T) {
		qrID, _ := s.set("alice", dataURL)
		_, ok := s.get("bob", qrID)
		assert.False(t, ok)
	})

	t.Run("错误 qr_id 取不到", func(t *testing.T) {
		qrID, _ := s.set("alice", dataURL)
		_, ok := s.get("alice", "deadbeef")
		assert.False(t, ok)
		// 取错 id 不应清掉正确的码
		_, ok = s.get("alice", qrID)
		assert.True(t, ok)
	})

	t.Run("新码顶掉旧码", func(t *testing.T) {
		old, _ := s.set("alice", dataURL)
		fresh, _ := s.set("alice", dataURL)
		assert.NotEqual(t, old, fresh)
		_, ok := s.get("alice", old)
		assert.False(t, ok)
	})

	t.Run("过期失效", func(t *testing.T) {
		qrID, _ := s.set("alice", dataURL)
		s.mu.Lock()
		e := s.entries["alice"]
		e.expires = time.Now().Add(-time.Second)
		s.entries["alice"] = e
		s.mu.Unlock()
		_, ok := s.get("alice", qrID)
		assert.False(t, ok)
	})

	t.Run("非法 base64 报错", func(t *testing.T) {
		_, err := s.set("alice", "data:image/png;base64,!!!not-base64!!!")
		assert.Error(t, err)
	})
}
