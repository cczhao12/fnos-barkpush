package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// bark-server 转发 APNs 最多等 20 秒才返回 500；客户端超时要比它长，
	// 才能拿到服务端真实报错，而不是自己的 context deadline exceeded。
	barkTimeout = 30 * time.Second
)

// 定时推送失败后的重试间隔；测试里会临时改小。
var barkRetryDelay = 3 * time.Second

var httpClient = &http.Client{Timeout: barkTimeout}

// normalizeServer 容忍用户只填 IP:端口，自动补协议、去尾部斜杠。
func normalizeServer(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return defaultServer
	}
	ls := strings.ToLower(s)
	if !strings.HasPrefix(ls, "http://") && !strings.HasPrefix(ls, "https://") {
		s = "https://" + s
	}
	return strings.TrimRight(s, "/")
}

func renderTemplate(s string) string {
	now := time.Now()
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "fnOS"
	}
	wd := []string{"一", "二", "三", "四", "五", "六", "日"}[weekdayMon(now)]
	r := strings.NewReplacer(
		"{{date}}", now.Format("2006-01-02"),
		"{{time}}", now.Format("15:04"),
		"{{datetime}}", now.Format("2006-01-02 15:04"),
		"{{weekday}}", "星期"+wd,
		"{{host}}", host,
	)
	return r.Replace(s)
}

type barkResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// barkPush 先走新版 POST /push（支持长文本），失败再回退旧版 GET 路径，
// 这样官方服务和各种自建分支都能用。
// volume 只在 critical（紧急通知）级别生效，Bark 取值 0-10；传 0 表示不指定、跟随手机音量。
func barkPush(server, key, title, body, level, group, sound, icon string, volume int) (bool, string) {
	key = strings.TrimSpace(key)
	if key == "" {
		return false, "未填写 Bark 设备 Key"
	}
	if !validLevel(level) {
		level = "active"
	}
	base := normalizeServer(server)

	payload := map[string]interface{}{
		"device_key": key,
		"title":      title,
		"body":       body,
		"level":      level,
	}
	if group != "" {
		payload["group"] = group
	}
	if sound != "" {
		payload["sound"] = sound
	}
	if icon != "" {
		payload["icon"] = icon
	}
	if volume > 0 && volume <= 10 {
		payload["volume"] = volume
	}

	var lastErr string

	if raw, err := json.Marshal(payload); err == nil {
		req, err := http.NewRequest(http.MethodPost, base+"/push", bytes.NewReader(raw))
		if err == nil {
			req.Header.Set("Content-Type", "application/json; charset=utf-8")
			req.Header.Set("User-Agent", "barkpush-fnos/2.0")
			if resp, err := httpClient.Do(req); err == nil {
				bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
				resp.Body.Close()
				var r barkResp
				if json.Unmarshal(bodyBytes, &r) == nil && r.Code == 200 {
					return true, "推送成功"
				}
				if r.Message != "" {
					lastErr = r.Message
				} else {
					lastErr = resp.Status
				}
			} else {
				lastErr = err.Error()
			}
		}
	}

	// 回退：GET /{key}/{title}/{body}
	u := base + "/" + url.PathEscape(key) + "/" + url.PathEscape(title) + "/" + url.PathEscape(body)
	q := url.Values{}
	q.Set("level", level)
	if group != "" {
		q.Set("group", group)
	}
	if sound != "" {
		q.Set("sound", sound)
	}
	if icon != "" {
		q.Set("icon", icon)
	}
	if volume > 0 && volume <= 10 {
		q.Set("volume", strconv.Itoa(volume))
	}
	req, err := http.NewRequest(http.MethodGet, u+"?"+q.Encode(), nil)
	if err != nil {
		return false, "地址不合法：" + err.Error()
	}
	req.Header.Set("User-Agent", "barkpush-fnos/2.0")
	resp, err := httpClient.Do(req)
	if err != nil {
		if lastErr != "" {
			return false, err.Error() + "（POST 结果：" + lastErr + "）"
		}
		return false, err.Error()
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var r barkResp
	if json.Unmarshal(bodyBytes, &r) == nil && r.Code == 200 {
		return true, "推送成功"
	}
	if r.Message != "" {
		return false, r.Message
	}
	if lastErr != "" {
		return false, lastErr
	}
	return false, "推送失败（HTTP " + resp.Status + "）"
}

// barkPushRetry 给定时任务用：第一次失败后隔几秒再推一次。
// 上游 APNs 偶尔会卡到 bark-server 的 20 秒上限返回 500，一次抖动不该直接变成漏推。
func barkPushRetry(server, key, title, body, level, group, sound, icon string, volume int) (bool, string) {
	ok, msg := barkPush(server, key, title, body, level, group, sound, icon, volume)
	if ok {
		return true, msg
	}
	logf("推送失败，%s后重试一次：%s", barkRetryDelay, msg)
	time.Sleep(barkRetryDelay)
	ok, msg = barkPush(server, key, title, body, level, group, sound, icon, volume)
	if ok {
		logf("重试推送成功")
	}
	return ok, msg
}
