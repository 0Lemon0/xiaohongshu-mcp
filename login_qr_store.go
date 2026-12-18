package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// loginQRStore 每用户当前登录二维码的内存短期缓存。
//
// get_login_qrcode 的工具结果只带短 qr_id（模型抄写 8 个字符不会出错），
// 业务侧（如 velox 的推送工具）拿 qr_id 并带该用户的 Bearer token 走
// GET /api/v1/login/qr/{qr_id} 取回 PNG，自行转 data URL 展示。
// 图片跟着扫码会话走，同一用户新取码顶掉旧码，过期即不可取。
type loginQRStore struct {
	mu      sync.Mutex
	entries map[string]loginQREntry
}

type loginQREntry struct {
	id      string
	png     []byte
	expires time.Time
}

// loginQRTTL 二维码可取回的时长，覆盖 4 分钟扫码窗口并留余量。
const loginQRTTL = 5 * time.Minute

var loginQRs = newLoginQRStore()

func newLoginQRStore() *loginQRStore {
	return &loginQRStore{entries: make(map[string]loginQREntry)}
}

// set 存入 uid 的登录二维码（data URL 形态），返回短 qr_id。
// 旧的未取完的码被顶掉（与待扫码会话一对一）。
func (s *loginQRStore) set(uid, dataURL string) (string, error) {
	b64 := strings.TrimPrefix(dataURL, "data:image/png;base64,")
	png, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", fmt.Errorf("decode qrcode base64 failed: %w", err)
	}

	var raw [4]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate qr id failed: %w", err)
	}
	qrID := hex.EncodeToString(raw[:])

	s.mu.Lock()
	s.entries[uid] = loginQREntry{id: qrID, png: png, expires: time.Now().Add(loginQRTTL)}
	s.mu.Unlock()
	return qrID, nil
}

// get 取 uid 的指定 qr_id 的二维码，过期或不存在返回 false。
// id 不匹配只返回失败，不清缓存——取错 id（含探测）不该废掉用户真实的码。
func (s *loginQRStore) get(uid, qrID string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entry, ok := s.entries[uid]
	if !ok || entry.id != qrID {
		return nil, false
	}
	if time.Now().After(entry.expires) {
		delete(s.entries, uid)
		return nil, false
	}
	return entry.png, true
}

// has 供测试与日志使用：返回 uid 是否有待取的码。
func (s *loginQRStore) has(uid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[uid]
	return ok && time.Now().Before(entry.expires)
}
