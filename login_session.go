package main

import (
	"sync"

	"github.com/go-rod/rod"
	"github.com/xpzouying/xiaohongshu-mcp/xiaohongshu"
)

// loginSessions 管理「已发出二维码、还在等扫码」的登录会话，按 uid 分桶。
//
// 取一次二维码就要留一个浏览器活着等扫码，否则检测不到登录、也存不了 cookie。
// 但没有任何东西拦着重复调用，于是每调一次就多一个浏览器活到超时为止。
// 这里的约束是：同一用户同一时刻只保留一个待扫码会话，开新的就把旧的关掉；
// 不同用户互不影响，各自的浏览器活各自的。
type loginSessions struct {
	mu       sync.Mutex
	seq      uint64
	sessions map[string]pendingLogin
}

// pendingLogin 某个用户当前在等扫码的会话。seq 用于 finish 自校验：
// 只有仍然是当前会话时才清登记，旧会话的收尾不会顶掉新会话。
type pendingLogin struct {
	seq      uint64
	cancel   func()
	action   *xiaohongshu.LoginAction
	page     *rod.Page
	needCode bool
}

// start 结束该 uid 上一个待扫码会话（如果有），登记新的，返回本次会话的序号。
func (l *loginSessions) start(uid string, cancel func(), action *xiaohongshu.LoginAction, page *rod.Page) uint64 {
	l.mu.Lock()
	prev, had := l.sessions[uid]
	l.seq++
	seq := l.seq
	if l.sessions == nil {
		l.sessions = make(map[string]pendingLogin)
	}
	l.sessions[uid] = pendingLogin{seq: seq, cancel: cancel, action: action, page: page}
	l.mu.Unlock()

	// 放到锁外调用：取消动作会触发对方 goroutine 的收尾，避免相互等待
	if had && prev.cancel != nil {
		prev.cancel()
	}
	return seq
}

// waiting 返回该 uid 当前在等扫码的会话（含等待浏览器），没有则 nil。
func (l *loginSessions) waiting(uid string) *pendingLogin {
	l.mu.Lock()
	defer l.mu.Unlock()
	w, ok := l.sessions[uid]
	if !ok {
		return nil
	}
	return &w
}

// setNeedCode 更新该 uid 会话的「等待短信验证码」标志。
func (l *loginSessions) setNeedCode(uid string, v bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if cur, ok := l.sessions[uid]; ok && cur.needCode != v {
		cur.needCode = v
		l.sessions[uid] = cur
	}
}

// finish 会话自己结束时清理登记。仅当它仍是该 uid 的当前会话才清，
// 否则会把后来者的登记抹掉，导致后来者永远不会被 start 关闭。
func (l *loginSessions) finish(uid string, seq uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if cur, ok := l.sessions[uid]; ok && cur.seq == seq {
		delete(l.sessions, uid)
	}
}
