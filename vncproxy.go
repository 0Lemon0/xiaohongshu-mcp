package main

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
)

// vncProxyHandler 反代容器内 noVNC（127.0.0.1:6080），
// 路径前缀 /debug/vnc/<XHS_VNC_SECRET> 为门禁，未配置即关闭路由。
func (s *AppServer) vncProxyHandler(c *gin.Context) {
	secret := os.Getenv("XHS_VNC_SECRET")
	if secret == "" || c.Param("secret") != secret {
		c.String(http.StatusUnauthorized, "vnc path 无效")
		return
	}

	target, err := url.Parse("http://127.0.0.1:6080")
	if err != nil {
		c.String(http.StatusInternalServerError, "noVNC 目标解析失败")
		return
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, err error) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("noVNC 不可达: " + err.Error()))
	}

	prefix := "/debug/vnc/" + secret
	c.Request.URL.Path = strings.TrimPrefix(c.Request.URL.Path, prefix)
	if c.Request.URL.Path == "" {
		c.Request.URL.Path = "/"
	}
	proxy.ServeHTTP(c.Writer, c.Request)
}
