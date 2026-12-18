package users

import (
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
)

// 多用户身份：由鉴权中间件从每用户的 Bearer token 解析出 uid，经 context
// 传到浏览器工厂，决定该用户独立的 cookies 路径与指纹 seed。
// uid 为空 = 单用户兼容模式，行为与上游完全一致。

// UsersEnv 多用户配置环境变量，格式 "uid:token,uid2:token2"。
const UsersEnv = "XHS_USERS"

// usersDirEnv 用户数据基目录环境变量，默认 "users"。
const usersDirEnv = "XHS_USERS_DIR"

type ctxKey struct{}

// WithUser 把 uid 塞进 context。uid 必须先过 ValidUID。
func WithUser(ctx context.Context, uid string) context.Context {
	return context.WithValue(ctx, ctxKey{}, uid)
}

// FromContext 取 uid，未设置返回 ""。
func FromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	uid, _ := ctx.Value(ctxKey{}).(string)
	return uid
}

// ValidUID 校验 uid 只含路径安全字符（防目录穿越）。空串返回 false。
func ValidUID(uid string) bool {
	if uid == "" {
		return false
	}
	for _, r := range uid {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// ParseTokens 解析 UsersEnv 格式为 token->uid 映射。
// 无效条目（uid 不合法、缺 token）跳过并汇入返回的 error，不整体失败。
func ParseTokens(s string) (map[string]string, error) {
	tokens := make(map[string]string)
	if strings.TrimSpace(s) == "" {
		return tokens, nil
	}

	var errs []string
	for _, entry := range strings.Split(s, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		uid, token, found := strings.Cut(entry, ":")
		uid, token = strings.TrimSpace(uid), strings.TrimSpace(token)
		if !found || !ValidUID(uid) || token == "" {
			errs = append(errs, fmt.Sprintf("invalid entry %q", entry))
			continue
		}
		if _, dup := tokens[token]; dup {
			errs = append(errs, fmt.Sprintf("duplicate token in entry %q", entry))
			continue
		}
		tokens[token] = uid
	}

	var err error
	if len(errs) > 0 {
		err = fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return tokens, err
}

// CookiePath 返回 uid 的 cookies 文件路径。基目录取 usersDirEnv（默认 "users"）。
// uid 必须已过 ValidUID。
func CookiePath(uid string) string {
	base := os.Getenv(usersDirEnv)
	if base == "" {
		base = "users"
	}
	return filepath.Join(base, uid, "cookies.json")
}

// FingerprintSeed 由 uid 派生稳定的指纹 seed（恒 >0）。
// 上游全局 XHS_FP_SEED 优先；未设时用它保证同一用户每次同一套指纹。
func FingerprintSeed(uid string) int {
	if uid == "" {
		return 0
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(uid))
	seed := int(h.Sum32())
	if seed <= 0 {
		return 1
	}
	return seed
}
