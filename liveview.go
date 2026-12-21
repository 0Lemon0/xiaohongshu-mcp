package main

import (
	"sync"

	"github.com/go-rod/rod"
)

// 活动页面注册表：业务工具的临时浏览器页面按 uid 登记，供 /debug/page-view 截图。
var (
	liveMu    sync.Mutex
	livePages = map[string]*rod.Page{}
)

func liveViewSet(uid string, p *rod.Page) {
	if uid == "" || p == nil {
		return
	}
	liveMu.Lock()
	livePages[uid] = p
	liveMu.Unlock()
}

func liveViewGet(uid string) *rod.Page {
	liveMu.Lock()
	defer liveMu.Unlock()
	return livePages[uid]
}

func liveViewClear(uid string) {
	liveMu.Lock()
	delete(livePages, uid)
	liveMu.Unlock()
}
