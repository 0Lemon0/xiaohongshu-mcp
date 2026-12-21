package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/go-rod/rod"
	"github.com/sirupsen/logrus"
	"github.com/xpzouying/headless_browser"
	"github.com/xpzouying/xiaohongshu-mcp/browser"
	"github.com/xpzouying/xiaohongshu-mcp/configs"
	"github.com/xpzouying/xiaohongshu-mcp/cookies"
	"github.com/xpzouying/xiaohongshu-mcp/pkg/downloader"
	"github.com/xpzouying/xiaohongshu-mcp/pkg/xhsutil"
	"github.com/xpzouying/xiaohongshu-mcp/users"
	"github.com/xpzouying/xiaohongshu-mcp/xiaohongshu"
)

// XiaohongshuService 小红书业务服务
type XiaohongshuService struct {
	logins loginSessions
}

// NewXiaohongshuService 创建小红书服务实例
func NewXiaohongshuService() *XiaohongshuService {
	return &XiaohongshuService{}
}

// PublishRequest 发布请求
type PublishRequest struct {
	Title         string   `json:"title" binding:"required"`
	Content       string   `json:"content" binding:"required"`
	Images        []string `json:"images" binding:"required,min=1"`
	Tags          []string `json:"tags,omitempty"`
	AtUsers       []string `json:"at_users,omitempty"`        // 需要 @ 的用户昵称列表
	ScheduleAt    string   `json:"schedule_at,omitempty"`     // 定时发布时间，ISO8601格式，为空则立即发布
	IsOriginal    bool     `json:"is_original,omitempty"`     // 是否声明原创
	IsAIGenerated bool     `json:"is_ai_generated,omitempty"` // 是否声明内容含AI合成
	Visibility    string   `json:"visibility,omitempty"`      // 可见范围: "公开可见"(默认), "仅自己可见", "仅互关好友可见"
	Products      []string `json:"products,omitempty"`        // 商品关键词列表，用于绑定带货商品
}

// LoginQrcodeResponse 登录扫码二维码
type LoginQrcodeResponse struct {
	Timeout    string `json:"timeout"`
	IsLoggedIn bool   `json:"is_logged_in"`
	Img        string `json:"img,omitempty"`
	// QRID 登录二维码的短引用，业务侧可带用户 token 经
	// GET /api/v1/login/qr/{qr_id} 取回图片（TTL 内有效）。
	QRID string `json:"qr_id,omitempty"`
}

// PublishResponse 发布响应
type PublishResponse struct {
	Title   string   `json:"title"`
	Content string   `json:"content"`
	Images  int      `json:"images"`
	AtUsers []string `json:"at_users,omitempty"`
	Status  string   `json:"status"`
}

// PublishVideoRequest 发布视频请求（仅支持本地单个视频文件）
type PublishVideoRequest struct {
	Title         string   `json:"title" binding:"required"`
	Content       string   `json:"content" binding:"required"`
	Video         string   `json:"video" binding:"required"`
	Tags          []string `json:"tags,omitempty"`
	ScheduleAt    string   `json:"schedule_at,omitempty"`     // 定时发布时间，ISO8601格式，为空则立即发布
	IsOriginal    bool     `json:"is_original,omitempty"`     // 是否声明原创
	IsAIGenerated bool     `json:"is_ai_generated,omitempty"` // 是否声明内容含AI合成
	Visibility    string   `json:"visibility,omitempty"`      // 可见范围: "公开可见"(默认), "仅自己可见", "仅互关好友可见"
	Products      []string `json:"products,omitempty"`        // 商品关键词列表，用于绑定带货商品
}

// PublishVideoResponse 发布视频响应
type PublishVideoResponse struct {
	Title   string `json:"title"`
	Content string `json:"content"`
	Video   string `json:"video"`
	Status  string `json:"status"`
}

// FeedsListResponse Feeds列表响应
type FeedsListResponse struct {
	Feeds []xiaohongshu.Feed `json:"feeds"`
	Count int                `json:"count"`
}

// UserProfileResponse 用户主页响应
type UserProfileResponse struct {
	UserBasicInfo xiaohongshu.UserBasicInfo      `json:"userBasicInfo"`
	Interactions  []xiaohongshu.UserInteractions `json:"interactions"`
	Feeds         []xiaohongshu.Feed             `json:"feeds"`
}

// DeleteCookies 删除 cookies 文件，用于登录重置
func (s *XiaohongshuService) DeleteCookies(ctx context.Context) error {
	cookiePath := cookiePathFor(ctx)
	cookieLoader := cookies.NewLoadCookie(cookiePath)
	return cookieLoader.DeleteCookies()
}

// SubmitLoginCodeResponse 提交登录短信验证码的响应
type SubmitLoginCodeResponse struct {
	Submitted bool   `json:"submitted"`
	Message   string `json:"message"`
}

// SubmitLoginCode 向该用户等待扫码的浏览器提交短信验证码（风控人工介入）。
func (s *XiaohongshuService) SubmitLoginCode(ctx context.Context, code string) (*SubmitLoginCodeResponse, error) {
	w := s.logins.waiting(users.FromContext(ctx))
	if w == nil {
		return nil, fmt.Errorf("当前没有进行中的扫码登录会话，请先获取登录二维码")
	}
	if err := w.action.SubmitVerificationCode(ctx, code); err != nil {
		return nil, err
	}
	return &SubmitLoginCodeResponse{Submitted: true, Message: "验证码已提交，验证通过后登录态自动保存"}, nil
}

// PageView 截取该用户浏览器当前画面：优先等待扫码会话，其次业务工具的活动页。
func (s *XiaohongshuService) PageView(uid string) ([]byte, error) {
	if w := s.logins.waiting(uid); w != nil {
		return w.page.Screenshot(false, nil)
	}
	if p := liveViewGet(uid); p != nil {
		img, err := p.Screenshot(false, nil)
		if err != nil {
			liveViewClear(uid)
			return nil, err
		}
		return img, nil
	}
	return nil, fmt.Errorf("当前无活动浏览器会话（agent 调用工具时自动出现画面）")
}

// LoginState 返回该 uid 的扫码会话状态与本地登录态判定。
// state: no_session（无进行中会话）/ waiting_scan（已出码待扫码）/
// waiting_code（已扫码，页面出现验证码输入框）。
func (s *XiaohongshuService) LoginState(ctx context.Context, since time.Time) (string, bool) {
	uid := users.FromContext(ctx)
	state := "no_session"
	if w := s.logins.waiting(uid); w != nil {
		state = "waiting_scan"
		if w.needCode {
			state = "waiting_code"
		}
	}
	return state, s.HasSavedLogin(ctx, since)
}

// HasSavedLogin 检查本地登录态文件是否存在，不起浏览器。
// since 非零时要求文件保存时间晚于它（区分陈旧 cookie 与本次新扫码）。
func (s *XiaohongshuService) HasSavedLogin(ctx context.Context, since time.Time) bool {
	fi, err := os.Stat(cookiePathFor(ctx))
	if err != nil {
		return false
	}
	return since.IsZero() || fi.ModTime().After(since)
}

// GetLoginQrcode 获取登录的扫码二维码
func (s *XiaohongshuService) GetLoginQrcode(ctx context.Context) (*LoginQrcodeResponse, error) {
	b, page := newBrowserWithPage(ctx)
	// 建页和取码都可能 panic。只有后台接手扫码后，才由它关闭浏览器。
	handedOff := false
	defer func() {
		if !handedOff {
			b.Close()
		}
	}()

	loginAction := xiaohongshu.NewLogin(page)

	img, loggedIn, err := loginAction.FetchQrcodeImage(ctx)
	if err != nil {
		return nil, err
	}

	timeout := 4 * time.Minute
	response := &LoginQrcodeResponse{
		Timeout: func() string {
			if loggedIn {
				return "0s"
			}
			return timeout.String()
		}(),
		Img:        img,
		IsLoggedIn: loggedIn,
	}

	if !loggedIn {
		qrID, err := loginQRs.set(users.FromContext(ctx), img)
		if err != nil {
			// 存不进去不影响主流程：还有 data URL 图片内容可用
			logrus.Warnf("缓存登录二维码失败（qr_id 不可用，请用图片数据）: %v", err)
		} else {
			response.QRID = qrID
		}
		s.waitScanInBackground(ctx, loginAction, page, b.Close, timeout)
		handedOff = true
	}

	return response, nil
}

// waitScanInBackground 在后台等用户扫码，扫上了就存到该用户的 cookie 文件。
//
// 浏览器必须一直活着才检测得到扫码，所以这里不能提前关；但也不能任由它堆积——
// 同一用户再取一次二维码就会把上一个还在等的会话关掉，同一时刻只留一个。
//
// 请求 ctx 在响应返回后就会被取消，后台 goroutine 只从中取 uid，
// 存 cookie 用脱钩的 context.Background() 派生。
func (s *XiaohongshuService) waitScanInBackground(
	reqCtx context.Context, loginAction *xiaohongshu.LoginAction, page *rod.Page, closeBrowser func(), timeout time.Duration,
) {
	uid := users.FromContext(reqCtx)
	ctxTimeout, cancel := context.WithTimeout(context.Background(), timeout)
	seq := s.logins.start(uid, cancel, loginAction, page)
	logrus.Infof("等待扫码登录（用户 %q），会话 #%d，超时 %s", uid, seq, timeout)

	go func() {
		debugPath := filepath.Join(filepath.Dir(cookiePathFor(users.WithUser(context.Background(), uid))), "debug-last.png")
		debugDir := filepath.Dir(debugPath)
		go func() {
			for ctxTimeout.Err() == nil {
				if img, err := page.Screenshot(false, nil); err == nil {
					_ = os.WriteFile(debugPath, img, 0644)
				}
				if data, err := json.MarshalIndent(loginAction.DumpDom(ctxTimeout), "", "  "); err == nil {
					_ = os.WriteFile(filepath.Join(debugDir, "debug-dom.json"), data, 0644)
				}
				time.Sleep(5 * time.Second)
			}
			_ = os.Remove(debugPath)
			_ = os.Remove(filepath.Join(debugDir, "debug-dom.json"))
		}()
		defer closeBrowser()
		defer cancel()
		defer s.logins.finish(uid, seq)

		if loginAction.PollLoginState(ctxTimeout, func(needCode bool) {
			s.logins.setNeedCode(uid, needCode)
			logrus.Infof("会话 #%d 检测到验证码输入框（用户 %q）", seq, uid)
		}) {
			if err := saveCookies(users.WithUser(context.Background(), uid), page); err != nil {
				logrus.Errorf("扫码成功但保存 cookies 失败，会话 #%d: %v", seq, err)
				return
			}
			logrus.Infof("扫码登录成功，cookies 已保存，会话 #%d", seq)
			return
		}

		// 没等到扫码：要么超时，要么被新取的二维码取代
		logrus.Infof("登录会话 #%d 结束，未检测到扫码（超时或已被新的二维码取代）", seq)
	}()
}

// PublishContent 发布内容
func (s *XiaohongshuService) PublishContent(ctx context.Context, req *PublishRequest) (*PublishResponse, error) {
	// 验证标题长度（小红书限制：最大20个字）
	if xhsutil.CalcTitleLength(req.Title) > 20 {
		return nil, fmt.Errorf("标题长度超过限制")
	}

	imagePaths, err := s.processImages(req.Images)
	if err != nil {
		return nil, err
	}

	var scheduleTime *time.Time
	if req.ScheduleAt != "" {
		t, err := time.Parse(time.RFC3339, req.ScheduleAt)
		if err != nil {
			return nil, fmt.Errorf("定时发布时间格式错误，请使用 ISO8601 格式: %v", err)
		}

		// 校验定时发布时间范围：1小时至14天
		now := time.Now()
		minTime := now.Add(1 * time.Hour)
		maxTime := now.Add(14 * 24 * time.Hour)

		if t.Before(minTime) {
			return nil, fmt.Errorf("定时发布时间必须至少在1小时后，当前设置: %s，最早可选: %s",
				t.Format("2006-01-02 15:04"), minTime.Format("2006-01-02 15:04"))
		}
		if t.After(maxTime) {
			return nil, fmt.Errorf("定时发布时间不能超过14天，当前设置: %s，最晚可选: %s",
				t.Format("2006-01-02 15:04"), maxTime.Format("2006-01-02 15:04"))
		}

		scheduleTime = &t
		logrus.Infof("设置定时发布时间: %s", t.Format("2006-01-02 15:04"))
	}

	content := xiaohongshu.PublishImageContent{
		Title:         req.Title,
		Content:       req.Content,
		Tags:          req.Tags,
		AtUsers:       req.AtUsers,
		ImagePaths:    imagePaths,
		ScheduleTime:  scheduleTime,
		IsOriginal:    req.IsOriginal,
		IsAIGenerated: req.IsAIGenerated,
		Visibility:    req.Visibility,
		Products:      req.Products,
	}

	if err := s.publishContent(ctx, content); err != nil {
		logrus.Errorf("发布内容失败: title=%s %v", content.Title, err)
		return nil, err
	}

	response := &PublishResponse{
		Title:   req.Title,
		Content: req.Content,
		Images:  len(imagePaths),
		AtUsers: req.AtUsers,
		Status:  "发布完成",
	}

	return response, nil
}

// processImages 处理图片列表，支持URL下载和本地路径
func (s *XiaohongshuService) processImages(images []string) ([]string, error) {
	processor := downloader.NewImageProcessor()
	return processor.ProcessImages(images)
}

// publishContent 执行内容发布
func (s *XiaohongshuService) publishContent(ctx context.Context, content xiaohongshu.PublishImageContent) error {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action, err := xiaohongshu.NewPublishImageAction(page)
	if err != nil {
		return err
	}

	return action.Publish(ctx, content)
}

// PublishVideo 发布视频（本地文件）
func (s *XiaohongshuService) PublishVideo(ctx context.Context, req *PublishVideoRequest) (*PublishVideoResponse, error) {
	// 标题长度校验（小红书限制：最大20个字）
	if xhsutil.CalcTitleLength(req.Title) > 20 {
		return nil, fmt.Errorf("标题长度超过限制")
	}

	// 本地视频文件校验
	if req.Video == "" {
		return nil, fmt.Errorf("必须提供本地视频文件")
	}
	if _, err := os.Stat(req.Video); err != nil {
		return nil, fmt.Errorf("视频文件不存在或不可访问: %v", err)
	}

	var scheduleTime *time.Time
	if req.ScheduleAt != "" {
		t, err := time.Parse(time.RFC3339, req.ScheduleAt)
		if err != nil {
			return nil, fmt.Errorf("定时发布时间格式错误，请使用 ISO8601 格式: %v", err)
		}

		// 校验定时发布时间范围：1小时至14天
		now := time.Now()
		minTime := now.Add(1 * time.Hour)
		maxTime := now.Add(14 * 24 * time.Hour)

		if t.Before(minTime) {
			return nil, fmt.Errorf("定时发布时间必须至少在1小时后，当前设置: %s，最早可选: %s",
				t.Format("2006-01-02 15:04"), minTime.Format("2006-01-02 15:04"))
		}
		if t.After(maxTime) {
			return nil, fmt.Errorf("定时发布时间不能超过14天，当前设置: %s，最晚可选: %s",
				t.Format("2006-01-02 15:04"), maxTime.Format("2006-01-02 15:04"))
		}

		scheduleTime = &t
		logrus.Infof("设置定时发布时间: %s", t.Format("2006-01-02 15:04"))
	}

	content := xiaohongshu.PublishVideoContent{
		Title:         req.Title,
		Content:       req.Content,
		Tags:          req.Tags,
		VideoPath:     req.Video,
		ScheduleTime:  scheduleTime,
		IsOriginal:    req.IsOriginal,
		IsAIGenerated: req.IsAIGenerated,
		Visibility:    req.Visibility,
		Products:      req.Products,
	}

	if err := s.publishVideo(ctx, content); err != nil {
		return nil, err
	}

	resp := &PublishVideoResponse{
		Title:   req.Title,
		Content: req.Content,
		Video:   req.Video,
		Status:  "发布完成",
	}
	return resp, nil
}

// publishVideo 执行视频发布
func (s *XiaohongshuService) publishVideo(ctx context.Context, content xiaohongshu.PublishVideoContent) error {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action, err := xiaohongshu.NewPublishVideoAction(page)
	if err != nil {
		return err
	}

	return action.PublishVideo(ctx, content)
}

// ListFeeds 获取Feeds列表
func (s *XiaohongshuService) ListFeeds(ctx context.Context) (*FeedsListResponse, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewFeedsListAction(page)

	feeds, err := action.GetFeedsList(ctx)
	if err != nil {
		logrus.Errorf("获取 Feeds 列表失败: %v", err)
		return nil, err
	}

	response := &FeedsListResponse{
		Feeds: feeds,
		Count: len(feeds),
	}

	return response, nil
}

func (s *XiaohongshuService) SearchFeeds(ctx context.Context, keyword string, filters ...xiaohongshu.FilterOption) (*FeedsListResponse, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewSearchAction(page)

	feeds, err := action.Search(ctx, keyword, filters...)
	if err != nil {
		return nil, err
	}

	response := &FeedsListResponse{
		Feeds: feeds,
		Count: len(feeds),
	}

	return response, nil
}

// GetFeedDetail 获取Feed详情
func (s *XiaohongshuService) GetFeedDetail(ctx context.Context, feedID, xsecToken string, loadAllComments bool) (*FeedDetailResponse, error) {
	return s.GetFeedDetailWithConfig(ctx, feedID, xsecToken, loadAllComments, xiaohongshu.DefaultCommentLoadConfig())
}

// GetFeedDetailWithConfig 使用配置获取Feed详情
func (s *XiaohongshuService) GetFeedDetailWithConfig(ctx context.Context, feedID, xsecToken string, loadAllComments bool, config xiaohongshu.CommentLoadConfig) (*FeedDetailResponse, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewFeedDetailAction(page)

	result, err := action.GetFeedDetailWithConfig(ctx, feedID, xsecToken, loadAllComments, config)
	if err != nil {
		return nil, err
	}

	response := &FeedDetailResponse{
		FeedID: feedID,
		Data:   result,
	}

	return response, nil
}

// UserProfile 获取用户信息。limit>0 时翻页加载到该条数。
func (s *XiaohongshuService) UserProfile(ctx context.Context, userID, xsecToken, tab string, limit int) (*UserProfileResponse, error) {
	parsed, err := xiaohongshu.ParseProfileTab(tab)
	if err != nil {
		return nil, err
	}

	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewUserProfileAction(page)

	result, err := action.UserProfile(ctx, userID, xsecToken, parsed, xiaohongshu.ProfileScrollConfig{TargetCount: limit})
	if err != nil {
		return nil, err
	}
	response := &UserProfileResponse{
		UserBasicInfo: result.UserBasicInfo,
		Interactions:  result.Interactions,
		Feeds:         result.Feeds,
	}

	return response, nil

}

// PostCommentToFeed 发表评论到Feed
func (s *XiaohongshuService) PostCommentToFeed(ctx context.Context, feedID, xsecToken, content string) (*PostCommentResponse, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewCommentFeedAction(page)

	if err := action.PostComment(ctx, feedID, xsecToken, content); err != nil {
		return nil, err
	}

	return &PostCommentResponse{FeedID: feedID, Success: true, Message: "评论发表成功"}, nil
}

// LikeFeed 点赞笔记
func (s *XiaohongshuService) LikeFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewLikeAction(page)
	if err := action.Like(ctx, feedID, xsecToken); err != nil {
		return nil, err
	}
	return &ActionResult{FeedID: feedID, Success: true, Message: "点赞成功或已点赞"}, nil
}

// UnlikeFeed 取消点赞笔记
func (s *XiaohongshuService) UnlikeFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewLikeAction(page)
	if err := action.Unlike(ctx, feedID, xsecToken); err != nil {
		return nil, err
	}
	return &ActionResult{FeedID: feedID, Success: true, Message: "取消点赞成功或未点赞"}, nil
}

// FavoriteFeed 收藏笔记
func (s *XiaohongshuService) FavoriteFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewFavoriteAction(page)
	if err := action.Favorite(ctx, feedID, xsecToken); err != nil {
		return nil, err
	}
	return &ActionResult{FeedID: feedID, Success: true, Message: "收藏成功或已收藏"}, nil
}

// UnfavoriteFeed 取消收藏笔记
func (s *XiaohongshuService) UnfavoriteFeed(ctx context.Context, feedID, xsecToken string) (*ActionResult, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewFavoriteAction(page)
	if err := action.Unfavorite(ctx, feedID, xsecToken); err != nil {
		return nil, err
	}
	return &ActionResult{FeedID: feedID, Success: true, Message: "取消收藏成功或未收藏"}, nil
}

// ReplyCommentToFeed 回复指定评论
func (s *XiaohongshuService) ReplyCommentToFeed(ctx context.Context, feedID, xsecToken, commentID, userID, content string) (*ReplyCommentResponse, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	action := xiaohongshu.NewCommentFeedAction(page)

	if err := action.ReplyToComment(ctx, feedID, xsecToken, commentID, userID, content); err != nil {
		return nil, err
	}

	return &ReplyCommentResponse{
		FeedID:          feedID,
		TargetCommentID: commentID,
		TargetUserID:    userID,
		Success:         true,
		Message:         "评论回复成功",
	}, nil
}

// GetUnreadCount 获取通知未读数
func (s *XiaohongshuService) GetUnreadCount(ctx context.Context) (*xiaohongshu.NotificationCount, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	return xiaohongshu.NewNotificationAction(page).UnreadCount(ctx)
}

// ListNotifications 获取指定分区的通知列表
func (s *XiaohongshuService) ListNotifications(ctx context.Context, tab string, limit int) (*xiaohongshu.NotificationList, error) {
	parsed, err := xiaohongshu.ParseNotificationTab(tab)
	if err != nil {
		return nil, err
	}

	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	return xiaohongshu.NewNotificationAction(page).List(ctx, parsed, limit)
}

// GetCreatorStats 获取创作者中心数据看板
func (s *XiaohongshuService) GetCreatorStats(ctx context.Context, days int) (*xiaohongshu.CreatorStats, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	return xiaohongshu.NewCreatorStatsAction(page).Overview(ctx, days)
}

// GetNoteStats 获取单篇笔记的数据详情
func (s *XiaohongshuService) GetNoteStats(ctx context.Context, noteID string) (*xiaohongshu.NoteStats, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	return xiaohongshu.NewCreatorStatsAction(page).Note(ctx, noteID)
}

// LikeNotification 给通知里的评论点赞或取消点赞
func (s *XiaohongshuService) LikeNotification(ctx context.Context, commentID string, unlike bool) (*xiaohongshu.NotificationLikeResult, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	return xiaohongshu.NewNotificationAction(page).Like(ctx, commentID, unlike)
}

// ReplyNotification 在通知页就地回复评论
func (s *XiaohongshuService) ReplyNotification(ctx context.Context, commentID, content string) (*xiaohongshu.NotificationReplyResult, error) {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	return xiaohongshu.NewNotificationAction(page).Reply(ctx, commentID, content)
}

// 不要再 defer page.Close()：rod 的 Page.Close 用不带超时的 ctx 等 TargetDestroyed，
// 页面卡住时会永远等下去，b.Close() 就轮不到执行（#932）。
//
// ctx 里的 uid（多用户模式）决定浏览器用哪份 cookies 和指纹 seed。
func newBrowser(ctx context.Context) *headless_browser.Browser {
	opts := []browser.Option{
		browser.WithFingerprintSeed(configs.FingerprintSeed()),
		browser.WithProxy(configs.Proxy()),
	}
	if uid := users.FromContext(ctx); uid != "" {
		opts = append(opts, browser.WithUser(uid))
	}
	return browser.NewBrowser(configs.IsHeadless(), opts...)
}

// newBrowserWithPage 创建业务浏览器与其页面，并注册到活动页表供 page-view 截图。
func newBrowserWithPage(ctx context.Context) (*headless_browser.Browser, *rod.Page) {
	b := newBrowser(ctx)
	page := b.NewPage()
	liveViewSet(users.FromContext(ctx), page)
	return b, page
}

// saveCookies 把页面 cookies 存到 ctx 所属用户的文件。
func saveCookies(ctx context.Context, page *rod.Page) error {
	cks, err := page.Browser().GetCookies()
	if err != nil {
		return err
	}

	data, err := json.Marshal(cks)
	if err != nil {
		return err
	}

	cookieLoader := cookies.NewLoadCookie(cookiePathFor(ctx))
	return cookieLoader.SaveCookies(data)
}

// withBrowserPage 执行需要浏览器页面的操作的通用函数
func withBrowserPage(ctx context.Context, fn func(*rod.Page) error) error {
	b, page := newBrowserWithPage(ctx)
	defer b.Close()


	return fn(page)
}

// GetMyProfile 获取当前登录用户的个人信息。limit>0 时翻页加载到该条数。
func (s *XiaohongshuService) GetMyProfile(ctx context.Context, tab string, limit int) (*UserProfileResponse, error) {
	parsed, err := xiaohongshu.ParseProfileTab(tab)
	if err != nil {
		return nil, err
	}

	var result *xiaohongshu.UserProfileResponse

	err = withBrowserPage(ctx, func(page *rod.Page) error {
		action := xiaohongshu.NewUserProfileAction(page)
		result, err = action.GetMyProfileViaSidebar(ctx, parsed, xiaohongshu.ProfileScrollConfig{TargetCount: limit})
		return err
	})

	if err != nil {
		return nil, err
	}

	response := &UserProfileResponse{
		UserBasicInfo: result.UserBasicInfo,
		Interactions:  result.Interactions,
		Feeds:         result.Feeds,
	}

	return response, nil
}
