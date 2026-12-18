package xiaohongshu

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/go-rod/rod"
	"github.com/sirupsen/logrus"
	"github.com/xpzouying/xiaohongshu-mcp/humanize"
)

// ProfileTab 个人主页的子 tab。
type ProfileTab string

const (
	TabNotes     ProfileTab = "note"
	TabFavorites ProfileTab = "fav"
	TabLiked     ProfileTab = "liked"
)

// ParseProfileTab 解析 tab 名，空值默认为「笔记」。
func ParseProfileTab(s string) (ProfileTab, error) {
	switch strings.TrimSpace(strings.ToLower(s)) {
	case "", "note", "notes", "笔记":
		return TabNotes, nil
	case "fav", "favorites", "favorite", "收藏":
		return TabFavorites, nil
	case "liked", "like", "点赞":
		return TabLiked, nil
	}
	return "", fmt.Errorf("未知的主页 tab %q，可选：note / fav / liked", s)
}

// tabLabel 子 tab 对应的页面文字。
var tabLabel = map[ProfileTab]string{
	TabNotes:     "笔记",
	TabFavorites: "收藏",
	TabLiked:     "点赞",
}

type UserProfileAction struct {
	page *rod.Page
}

func NewUserProfileAction(page *rod.Page) *UserProfileAction {
	pp := page.Timeout(60 * time.Second)
	return &UserProfileAction{page: pp}
}

// UserProfile 获取用户基本信息及指定 tab 下的帖子。
// scroll 控制翻页：零值只取首屏（与历史行为一致）。
func (u *UserProfileAction) UserProfile(ctx context.Context, userID, xsecToken string, tab ProfileTab, scroll ProfileScrollConfig) (*UserProfileResponse, error) {
	page := u.page.Context(ctx).Timeout(60 * time.Second) // 重设被 .Context 清掉的 deadline

	searchURL := makeUserProfileURL(userID, xsecToken, tab)
	page.MustNavigate(searchURL)
	page.MustWaitStable()

	return u.extractUserProfileData(ctx, page, tab, scroll)
}

// ProfileScrollConfig 主页 tab 内容的翻页加载配置。
type ProfileScrollConfig struct {
	// TargetCount 目标条数，滚动加载直到达到。0 = 不翻页，只取首屏。
	TargetCount int
	// MaxScrolls 滚动轮数上限（保险丝）。0 用默认值。
	MaxScrolls int
}

const (
	defaultProfileMaxScrolls = 25
	profileStagnantRounds    = 4 // 连续 N 轮无新增笔记即判定到底
)

// extractUserProfileData 从页面中提取用户资料数据的通用方法
func (u *UserProfileAction) extractUserProfileData(ctx context.Context, page *rod.Page, tab ProfileTab, scroll ProfileScrollConfig) (*UserProfileResponse, error) {
	page.MustWait(`() => window.__INITIAL_STATE__ !== undefined`)

	userDataResult := page.MustEval(`() => {
		if (window.__INITIAL_STATE__ &&
		    window.__INITIAL_STATE__.user &&
		    window.__INITIAL_STATE__.user.userPageData) {
			const userPageData = window.__INITIAL_STATE__.user.userPageData;
			const data = userPageData.value !== undefined ? userPageData.value : userPageData._value;
			if (data) {
				return JSON.stringify(data);
			}
		}
		return "";
	}`).String()

	if userDataResult == "" {
		return nil, fmt.Errorf("user.userPageData.value not found in __INITIAL_STATE__")
	}

	// 解析用户信息
	var userPageData struct {
		Interactions []UserInteractions `json:"interactions"`
		BasicInfo    UserBasicInfo      `json:"basicInfo"`
	}
	if err := json.Unmarshal([]byte(userDataResult), &userPageData); err != nil {
		return nil, fmt.Errorf("failed to unmarshal userPageData: %w", err)
	}

	feeds, err := activeTabNotes(page, tab)
	if err != nil {
		return nil, err
	}

	if scroll.TargetCount > 0 {
		feeds = u.scrollMoreFeeds(ctx, page, tab, feeds, scroll)
	}

	// 组装响应
	return &UserProfileResponse{
		UserBasicInfo: userPageData.BasicInfo,
		Interactions:  userPageData.Interactions,
		Feeds:         feeds,
	}, nil
}

// activeTabNotes 提取 __INITIAL_STATE__ 里当前 tab 的笔记列表。
// tab 不符时报错，避免把别的 tab 的内容当成结果返回。
func activeTabNotes(page *rod.Page, tab ProfileTab) ([]Feed, error) {
	// 获取用户帖子及当前 tab：window.__INITIAL_STATE__.user
	notesResult := page.MustEval(`() => {
		const u = window.__INITIAL_STATE__ && window.__INITIAL_STATE__.user;
		if (!u || !u.notes) return "";
		const unwrap = (o) => (o && o.value !== undefined) ? o.value : (o && o._value);
		const notes = unwrap(u.notes);
		if (!notes) return "";
		const active = unwrap(u.activeTab) || {};
		return JSON.stringify({notes: notes, index: active.index || 0, query: active.query || ""});
	}`).String()

	if notesResult == "" {
		return nil, fmt.Errorf("user.notes.value not found in __INITIAL_STATE__")
	}

	var notesData struct {
		Notes [][]Feed `json:"notes"`
		Index int      `json:"index"`
		Query string   `json:"query"`
	}
	if err := json.Unmarshal([]byte(notesResult), &notesData); err != nil {
		return nil, fmt.Errorf("failed to unmarshal notes: %w", err)
	}

	// tab 不符时报错，避免把别的 tab 的内容当成结果返回
	want := tab
	if want == "" {
		want = TabNotes
	}
	if notesData.Query != "" && ProfileTab(notesData.Query) != want {
		return nil, fmt.Errorf("当前 tab 为 %q，与请求的 %q 不符", notesData.Query, want)
	}

	// 每个 tab 的内容存在各自的下标里，只取当前 tab 的，避免混入其他 tab
	if notesData.Index >= 0 && notesData.Index < len(notesData.Notes) {
		return append([]Feed(nil), notesData.Notes[notesData.Index]...), nil
	}
	return nil, nil
}

// mergeFeeds 把 current 里未出现过的笔记（按 id 去重）追加到 feeds，
// 返回追加后的列表与新增条数。id 为空的条目跳过。
func mergeFeeds(seen map[string]bool, feeds []Feed, current []Feed) ([]Feed, int) {
	added := 0
	for _, f := range current {
		if f.ID == "" || seen[f.ID] {
			continue
		}
		seen[f.ID] = true
		feeds = append(feeds, f)
		added++
	}
	return feeds, added
}

// scrollMoreFeeds 翻页加载当前 tab 的笔记：滚动一轮、重新提取、按笔记 id 去重合并。
// 停止条件：达到目标条数、连续 profileStagnantRounds 轮无新增（判定到底）、
// 或滚动轮数上限。滚动复用 humanScroll（profile 页与详情页共用 .note-scroller
// 滚动容器）；无新增才是可靠的到底信号，位移只作参考。
func (u *UserProfileAction) scrollMoreFeeds(ctx context.Context, page *rod.Page, tab ProfileTab, feeds []Feed, cfg ProfileScrollConfig) []Feed {
	seen := make(map[string]bool, len(feeds))
	for _, f := range feeds {
		if f.ID != "" {
			seen[f.ID] = true
		}
	}

	maxScrolls := cfg.MaxScrolls
	if maxScrolls <= 0 {
		maxScrolls = defaultProfileMaxScrolls
	}

	stagnant := 0
	for round := 0; round < maxScrolls; round++ {
		if cfg.TargetCount > 0 && len(feeds) >= cfg.TargetCount {
			break
		}
		if err := ctx.Err(); err != nil {
			logrus.Debugf("上下文已取消，停止主页翻页: %v", err)
			break
		}

		humanScroll(ctx, page, "normal", false, 1)
		humanize.Delay(ctx, humanize.BetweenScroll) // 等懒加载渲染

		current, err := activeTabNotes(page, tab)
		if err != nil {
			// 提取失败按无新增处理，不中断整个翻页
			stagnant++
		} else {
			var added int
			feeds, added = mergeFeeds(seen, feeds, current)
			if added > 0 {
				stagnant = 0
				logrus.Debugf("主页翻页第 %d 轮：新增 %d 条，累计 %d 条", round+1, added, len(feeds))
			} else {
				stagnant++
			}
		}

		if stagnant >= profileStagnantRounds {
			logrus.Debugf("主页翻页：连续 %d 轮无新增，判定到底，共 %d 条", stagnant, len(feeds))
			break
		}
	}

	if cfg.TargetCount > 0 && len(feeds) > cfg.TargetCount {
		feeds = feeds[:cfg.TargetCount]
	}
	return feeds
}

func makeUserProfileURL(userID, xsecToken string, tab ProfileTab) string {
	url := fmt.Sprintf("https://www.xiaohongshu.com/user/profile/%s?xsec_token=%s&xsec_source=pc_note", userID, xsecToken)
	if tab != "" && tab != TabNotes {
		url += fmt.Sprintf("&tab=%s&subTab=note", tab)
	}
	return url
}

func (u *UserProfileAction) GetMyProfileViaSidebar(ctx context.Context, tab ProfileTab, scroll ProfileScrollConfig) (*UserProfileResponse, error) {
	page := u.page.Context(ctx).Timeout(60 * time.Second) // 重设被 .Context 清掉的 deadline

	// 创建导航动作
	navigate := NewNavigate(page)

	// 通过侧边栏导航到个人主页
	if err := navigate.ToProfilePage(ctx); err != nil {
		return nil, fmt.Errorf("failed to navigate to profile page via sidebar: %w", err)
	}

	// 等待页面加载完成并获取 __INITIAL_STATE__
	page.MustWaitStable()

	if err := u.selectTab(ctx, page, tab); err != nil {
		return nil, err
	}

	return u.extractUserProfileData(ctx, page, tab, scroll)
}

// selectTab 切到目标子 tab。「笔记」是默认 tab，无需点击。
func (u *UserProfileAction) selectTab(ctx context.Context, page *rod.Page, tab ProfileTab) error {
	if tab == "" || tab == TabNotes {
		return nil
	}

	label := tabLabel[tab]
	elems, err := page.Elements(`.reds-tab-item.sub-tab-list`)
	if err != nil {
		return fmt.Errorf("未找到主页子 tab: %w", err)
	}

	for _, elem := range elems {
		text, err := elem.Text()
		if err != nil || strings.TrimSpace(text) != label {
			continue
		}
		humanize.Delay(ctx, humanize.BeforeClick)
		if err := humanize.Click(elem); err != nil {
			return fmt.Errorf("切换到 %s 失败: %w", label, err)
		}
		humanize.Delay(ctx, humanize.AfterClick)
		page.MustWaitStable()
		return nil
	}
	return fmt.Errorf("未找到子 tab %q", label)
}
