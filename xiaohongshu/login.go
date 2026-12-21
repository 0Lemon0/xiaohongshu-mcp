package xiaohongshu

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/go-rod/rod"
	rodinput "github.com/go-rod/rod/lib/input"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"github.com/xpzouying/xiaohongshu-mcp/humanize"
)

type LoginAction struct {
	page *rod.Page
}

func NewLogin(page *rod.Page) *LoginAction {
	return &LoginAction{page: page}
}

func (a *LoginAction) CheckLoginStatus(ctx context.Context) (bool, error) {
	// 加超时保护：只是查登录态的快速检查，不应无限挂（登录扫码的等待在 Login/WaitForLogin 里）
	pp := a.page.Context(ctx).Timeout(30 * time.Second)
	pp.MustNavigate("https://www.xiaohongshu.com/explore").MustWaitLoad()

	time.Sleep(1 * time.Second)

	exists, _, err := pp.Has(`.main-container .user .link-wrapper .channel`)
	if err != nil {
		return false, errors.Wrap(err, "check login status failed")
	}

	if !exists {
		return false, errors.Wrap(err, "login status element not found")
	}

	return true, nil
}

// CurrentUser 当前登录用户的基础信息。
type CurrentUser struct {
	Nickname string `json:"nickname"`
	UserID   string `json:"userId"`
}

// CurrentUser 从当前页面的 __INITIAL_STATE__ 读取登录用户信息。
// 需在 CheckLoginStatus 之后调用：复用已加载的 explore 页，不做额外导航。
func (a *LoginAction) CurrentUser(ctx context.Context) (*CurrentUser, error) {
	pp := a.page.Context(ctx).Timeout(10 * time.Second)

	res, err := pp.Eval(`() => {
		const u = window.__INITIAL_STATE__ && window.__INITIAL_STATE__.user;
		const info = u && u.userInfo && u.userInfo.value !== undefined ? u.userInfo.value : (u && u.userInfo);
		if (!info || info.guest) return "";
		return JSON.stringify({nickname: info.nickname, userId: info.userId || info.user_id});
	}`)
	if err != nil {
		return nil, errors.Wrap(err, "read current user state failed")
	}

	raw := res.Value.String()
	if raw == "" {
		return nil, errors.New("current user not found in page state")
	}

	var user CurrentUser
	if err := json.Unmarshal([]byte(raw), &user); err != nil {
		return nil, errors.Wrap(err, "unmarshal current user failed")
	}

	return &user, nil
}

func (a *LoginAction) Login(ctx context.Context) error {
	pp := a.page.Context(ctx)

	// 导航到小红书首页，这会触发二维码弹窗
	pp.MustNavigate("https://www.xiaohongshu.com/explore").MustWaitLoad()

	time.Sleep(2 * time.Second)

	if exists, _, _ := pp.Has(".main-container .user .link-wrapper .channel"); exists {
		return nil
	}

	pp.MustElement(".main-container .user .link-wrapper .channel")

	return nil
}

func (a *LoginAction) FetchQrcodeImage(ctx context.Context) (string, bool, error) {
	// 取码全程限时：风控墙会让二维码永不出现，无限挂会把调用方拖到超时
	pp := a.page.Context(ctx).Timeout(45 * time.Second)

	// 导航到小红书首页，这会触发二维码弹窗
	pp.MustNavigate("https://www.xiaohongshu.com/explore").MustWaitLoad()

	time.Sleep(2 * time.Second)

	if exists, _, _ := pp.Has(".main-container .user .link-wrapper .channel"); exists {
		return "", true, nil
	}

	if strings.Contains(pp.MustInfo().URL, "/website-login/captcha") {
		return "", false, errors.New("小红书触发了安全验证（验证码墙），当前出口 IP 被风控，无法获取登录二维码，请稍后重试")
	}

	el, err := pp.Element(".login-container .qrcode-img")
	if err != nil {
		return "", false, errors.Wrap(err, "get qrcode element failed")
	}
	src, err := el.Attribute("src")
	if err != nil {
		return "", false, errors.Wrap(err, "get qrcode src failed")
	}
	if src == nil || len(*src) == 0 {
		return "", false, errors.New("qrcode src is empty")
	}

	return *src, false, nil
}

// codeInputSelectors 扫码后风控短信验证弹窗的输入框候选选择器。
var codeInputSelectors = []string{
	"input[placeholder*='验证码']",
	".login-container input:not([type='password'])",
	"input[placeholder*='验证']",
}

// PollLoginState 轮询等待扫码结果：登录完成返回 true；每轮把「验证码输入框
// 是否出现」 Sticky 上报给 onNeedCode（风控短信场景的人工介入信号）。
func (a *LoginAction) PollLoginState(ctx context.Context, onNeedCode func(bool)) bool {
	pp := a.page.Context(ctx)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	needCode := false
	errStreak := 0

	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			el, err := pp.Element(".main-container .user .link-wrapper .channel")
			if err == nil && el != nil {
				return true
			}
			if err != nil {
				errStreak++
				if errStreak == 1 || errStreak%20 == 0 {
					logrus.Infof("登录轮询查询异常（连续 %d 次）: %v", errStreak, err)
				}
			} else {
				errStreak = 0
			}
			if needCode {
				continue
			}
			for _, sel := range codeInputSelectors {
				els, err := pp.Elements(sel)
				if err != nil {
					continue
				}
				visible := false
				for _, el := range els {
					if ok, _ := humanize.CheckVisible(el); ok {
						visible = true
						break
					}
				}
				if visible {
					needCode = true
					if onNeedCode != nil {
						onNeedCode(true)
					}
					break
				}
			}
		}
	}
}

func (a *LoginAction) WaitForLogin(ctx context.Context) bool {
	pp := a.page.Context(ctx)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
			el, err := pp.Element(".main-container .user .link-wrapper .channel")
			if err == nil && el != nil {
				return true
			}
		}
	}
}

// SubmitVerificationCode 在扫码后弹出的短信验证弹窗里提交验证码。
// 浏览器仍停在验证页；验证通过后由 WaitForLogin 检测登录态并存 cookie。
func (a *LoginAction) SubmitVerificationCode(ctx context.Context, code string) error {
	pp := a.page.Context(ctx).Timeout(30 * time.Second)

	input, err := firstVisibleInput(pp, codeInputSelectors, 6*time.Second)
	if err != nil {
		return errors.New("当前页面没有验证码输入框（可能未触发短信验证，或已完成登录）")
	}

	if err := humanize.Type(ctx, input, code); err != nil {
		return errors.Wrap(err, "输入验证码失败")
	}

	// 点弹窗内的确认按钮（按文本匹配），找不到则回车兜底
	buttons, err := pp.Elements("button")
	if err != nil {
		return errors.Wrap(err, "查找提交按钮失败")
	}
	for _, el := range buttons {
		text, err := el.Text()
		if err != nil {
			continue
		}
		if strings.Contains(text, "确定") || strings.Contains(text, "登录") ||
			strings.Contains(text, "提交") || strings.Contains(text, "验证") {
			if err := humanize.Click(el); err != nil {
				return errors.Wrap(err, "点击提交按钮失败")
			}
			return nil
		}
	}
	return errors.Wrap(pp.Keyboard.Press(rodinput.Enter), "未找到提交按钮，回车提交失败")
}

// firstVisibleInput 在等待窗口内按候选选择器查找第一个可见输入框。
func firstVisibleInput(pp *rod.Page, selectors []string, wait time.Duration) (*rod.Element, error) {
	deadline := time.Now().Add(wait)
	for {
		for _, sel := range selectors {
			els, err := pp.Elements(sel)
			if err != nil {
				continue
			}
			for _, el := range els {
				if visible, _ := humanize.CheckVisible(el); visible {
					return el, nil
				}
			}
		}
		if time.Now().After(deadline) {
			return nil, errors.New("no visible code input")
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// DumpDom 结构化输出页面概要：URL、全部输入框（穿透 shadow DOM）、
// iframe 清单（区分同源/跨域）、可见文本摘要。写选择器前先用它看真实结构。
func (a *LoginAction) DumpDom(ctx context.Context) map[string]any {
	pp := a.page.Context(ctx).Timeout(15 * time.Second)
	res, err := pp.Eval(`() => {
		const out = {url: location.href, inputs: [], iframes: [], text: (document.body ? document.body.innerText.slice(0, 400) : '')};
		const desc = (el) => ({
			tag: el.tagName, type: el.type || '', placeholder: el.placeholder || '',
			id: el.id || '', cls: String(el.className || '').slice(0, 100),
			visible: !!(el.offsetParent || el.getClientRects().length)
		});
		const walk = (root, path) => {
			root.querySelectorAll('input').forEach(el => out.inputs.push({path, ...desc(el)}));
			root.querySelectorAll('iframe').forEach(f => {
				let child = null;
				try { child = f.contentDocument; } catch (e) {}
				if (child) {
					out.iframes.push({src: String(f.src || '').slice(0, 120), path, sameOrigin: true});
					walk(child, path + ' > iframe');
				} else {
					out.iframes.push({src: String(f.src || '').slice(0, 120), path, sameOrigin: false});
				}
			});
			root.querySelectorAll('*').forEach(el => { if (el.shadowRoot) walk(el.shadowRoot, path + ' > shadow#' + (el.id || el.tagName)); });
		};
		walk(document, 'main');
		return JSON.stringify(out);
	}`)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(res.Value.String()), &out); err != nil {
		return map[string]any{"error": err.Error()}
	}
	return out
}
