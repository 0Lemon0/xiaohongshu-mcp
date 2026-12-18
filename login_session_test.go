package main

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestLoginSessions 固定「同一用户同一时刻只保留一个待扫码会话」这条约束，
// 以及不同用户互不影响。
//
// 这是浏览器不再堆积的依据：每个待扫码会话都占着一个浏览器活到超时为止，
// 只要新会话没能关掉旧的，进程就会累积。
func TestLoginSessions(t *testing.T) {
	t.Run("开新会话会关掉上一个", func(t *testing.T) {
		var l loginSessions
		closed := 0

		l.start("alice", func() { closed++ }, nil, nil)
		assert.Equal(t, 0, closed, "第一个会话不该被关")

		l.start("alice", func() {}, nil, nil)
		assert.Equal(t, 1, closed, "开第二个时应关掉第一个")
	})

	t.Run("第一个会话无需关闭任何东西", func(t *testing.T) {
		var l loginSessions
		assert.NotPanics(t, func() { l.start("alice", func() {}, nil, nil) })
	})

	t.Run("会话结束后不会再被关第二次", func(t *testing.T) {
		var l loginSessions
		closed := 0

		seq := l.start("alice", func() { closed++ }, nil, nil)
		l.finish("alice", seq)

		l.start("alice", func() {}, nil, nil)
		assert.Equal(t, 0, closed, "已结束的会话不该再被关闭")
	})

	t.Run("旧会话的收尾不会顶掉新会话", func(t *testing.T) {
		var l loginSessions
		newClosed := 0

		oldSeq := l.start("alice", func() {}, nil, nil)
		l.start("alice", func() { newClosed++ }, nil, nil) // 新会话上位

		// 旧会话此时才走完收尾，它必须认出自己已不是当前会话
		l.finish("alice", oldSeq)

		// 再开一个：如果上一步误清了登记，新会话就永远关不掉了
		l.start("alice", func() {}, nil, nil)
		assert.Equal(t, 1, newClosed, "新会话仍应被后来者关闭")
	})

	t.Run("不同用户互不影响", func(t *testing.T) {
		var l loginSessions
		aliceClosed := 0

		l.start("alice", func() { aliceClosed++ }, nil, nil)
		l.start("bob", func() {}, nil, nil)
		assert.Equal(t, 0, aliceClosed, "bob 开会话不该关掉 alice 的")

		// alice 自己的旧会话只被 alice 的新会话顶掉
		l.start("alice", func() {}, nil, nil)
		assert.Equal(t, 1, aliceClosed)
	})

	t.Run("并发开会话时每个序号唯一", func(t *testing.T) {
		var l loginSessions
		const n = 50

		var mu sync.Mutex
		seen := make(map[uint64]bool, n)

		var wg sync.WaitGroup
		for range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				seq := l.start("alice", func() {}, nil, nil)
				mu.Lock()
				seen[seq] = true
				mu.Unlock()
			}()
		}
		wg.Wait()

		assert.Len(t, seen, n, "序号必须唯一，否则 finish 会误清别人的登记")
	})
}
