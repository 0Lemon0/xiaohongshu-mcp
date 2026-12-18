package xiaohongshu

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestMergeFeeds 翻页合并的去重语义：新笔记追加、重复与空 id 跳过。
func TestMergeFeeds(t *testing.T) {
	seen := map[string]bool{"a": true}
	feeds := []Feed{{ID: "a"}}

	// 1 新增、1 重复、1 空 id
	feeds, added := mergeFeeds(seen, feeds, []Feed{{ID: "b"}, {ID: "a"}, {ID: ""}})
	assert.Equal(t, 1, added)
	assert.Len(t, feeds, 2)
	assert.Equal(t, "b", feeds[1].ID)

	// 全部重复时不增长
	feeds, added = mergeFeeds(seen, feeds, []Feed{{ID: "a"}, {ID: "b"}})
	assert.Zero(t, added)
	assert.Len(t, feeds, 2)
}

// TestProfileScrollConfigZero 翻页配置零值语义：TargetCount=0 表示不翻页。
// 这由调用方（extractUserProfileData）保证，这里钉住字段默认值不漂移。
func TestProfileScrollConfigZero(t *testing.T) {
	var cfg ProfileScrollConfig
	assert.Zero(t, cfg.TargetCount)
	assert.Zero(t, cfg.MaxScrolls)
}
