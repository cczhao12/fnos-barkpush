package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type stateResp struct {
	Version    string       `json:"version"`
	Now        string       `json:"now"`
	BarkServer string       `json:"bark_server"`
	DefaultKey string       `json:"default_key"`
	Recipients []*Recipient `json:"recipients"`
	Tasks      []taskView   `json:"tasks"`
	History    []History    `json:"history"`
}

func (a *App) snapshot() stateResp {
	cfg := a.store.View()
	now := time.Now()
	tasks := make([]taskView, 0, len(cfg.Tasks))
	for _, t := range cfg.Tasks {
		if t == nil {
			continue
		}
		next := ""
		if t.Enabled {
			if nx, ok := nextOccurrence(t, now); ok {
				next = nx.Format(tsLayout)
			}
		}
		cp := *t
		_, _, who := resolveTarget(&cfg, t)
		tasks = append(tasks, taskView{Task: &cp, NextRun: next, RecipientName: who})
	}
	return stateResp{
		Version:    a.version,
		Now:        now.Format(tsLayout),
		BarkServer: cfg.BarkServer,
		DefaultKey: cfg.DefaultKey,
		Recipients: cfg.Recipients,
		Tasks:      tasks,
		History:    cfg.History,
	}
}

func writeJSON(w http.ResponseWriter, code int, v interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func okState(w http.ResponseWriter, a *App) {
	writeJSON(w, 200, map[string]interface{}{"ok": true, "state": a.snapshot()})
}

func fail(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]interface{}{"ok": false, "error": msg})
}

// mergeTask 把前端提交的字段覆盖到已有任务上（未提交的字段保持原值），
// 这样「启用/暂停」这种只发一个 enabled 的请求也能复用同一接口。
func decodeMap(r *http.Request) (map[string]interface{}, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var m map[string]interface{}
	if len(strings.TrimSpace(string(b))) == 0 {
		return map[string]interface{}{}, nil
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func applyMap(t *Task, m map[string]interface{}) {
	for k, v := range m {
		switch k {
		case "id", "created", "last_run", "last_result", "last_result_ok", "finished", "next_run", "recipient_name":
			continue
		case "recipient_id":
			if s, ok := v.(string); ok {
				t.RecipientID = strings.TrimSpace(s)
			}
		case "name":
			if s, ok := v.(string); ok {
				t.Name = s
			}
		case "enabled":
			if b, ok := v.(bool); ok {
				t.Enabled = b
				// 重新启用的任务不再是「已终止」
				if b {
					t.Finished = false
				}
			}
		case "server":
			if s, ok := v.(string); ok {
				t.Server = s
			}
		case "key":
			if s, ok := v.(string); ok {
				t.Key = s
			}
		case "title":
			if s, ok := v.(string); ok {
				t.Title = s
			}
		case "body":
			if s, ok := v.(string); ok {
				t.Body = s
			}
		case "level":
			if s, ok := v.(string); ok {
				t.Level = s
			}
		case "group":
			if s, ok := v.(string); ok {
				t.Group = s
			}
		case "sound":
			if s, ok := v.(string); ok {
				t.Sound = s
			}
		case "volume":
			switch n := v.(type) {
			case float64:
				t.Volume = int(n)
			case string:
				if p, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
					t.Volume = p
				}
			}
		case "icon":
			if s, ok := v.(string); ok {
				t.Icon = s
			}
		case "schedule":
			raw, err := json.Marshal(v)
			if err != nil {
				continue
			}
			var sc Schedule
			if json.Unmarshal(raw, &sc) != nil {
				continue
			}
			t.Schedule = sc
		}
	}
}

func newID(cfg Config) string {
	base := time.Now().UnixMilli()
	for i := 0; i < 1000; i++ {
		id := "t" + itoa(base+int64(i))
		dup := false
		for _, t := range cfg.Tasks {
			if t != nil && t.ID == id {
				dup = true
				break
			}
		}
		if !dup {
			return id
		}
	}
	return "t" + itoa(time.Now().UnixNano())
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func findTask(c *Config, id string) *Task {
	for _, t := range c.Tasks {
		if t != nil && t.ID == id {
			return t
		}
	}
	return nil
}

func applyRecipient(r *Recipient, m map[string]interface{}) {
	if s, ok := m["name"].(string); ok {
		r.Name = s
	}
	if s, ok := m["server"].(string); ok {
		r.Server = s
	}
	if s, ok := m["key"].(string); ok {
		r.Key = s
	}
}

func newRecipientID(c Config) string {
	base := time.Now().UnixMilli()
	for i := 0; i < 1000; i++ {
		id := "r" + itoa(base+int64(i))
		if findRecipient(&c, id) == nil {
			return id
		}
	}
	return "r" + itoa(time.Now().UnixNano())
}

func (a *App) deleteRecipient(w http.ResponseWriter, id string) {
	var exists bool
	var name string
	var used int
	_, err := a.store.Mutate(func(c *Config) {
		used = 0
		for _, t := range c.Tasks {
			if t != nil && t.RecipientID == id {
				used++
			}
		}
		if used > 0 {
			return
		}
		for i, r := range c.Recipients {
			if r != nil && r.ID == id {
				exists = true
				name = r.Name
				c.Recipients = append(c.Recipients[:i], c.Recipients[i+1:]...)
				return
			}
		}
	})
	if err != nil {
		fail(w, 500, "删除失败："+err.Error())
		return
	}
	if used > 0 && !exists {
		fail(w, 409, "还有 "+itoa(int64(used))+" 个任务在给这台设备发消息，先改掉它们再删")
		return
	}
	if !exists {
		fail(w, 404, "设备不存在")
		return
	}
	logf("删除接收设备：%s", name)
	okState(w, a)
}

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		a.handleAPI(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	a.serveStatic(w, r)
}

func (a *App) handleAPI(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimSuffix(r.URL.Path, "/")
	post := r.Method == http.MethodPost

	switch {
	case p == "/api/state" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		writeJSON(w, 200, a.snapshot())

	case p == "/api/ping":
		writeJSON(w, 200, map[string]interface{}{"ok": true, "version": a.version})

	case p == "/api/settings" && post:
		m, err := decodeMap(r)
		if err != nil {
			fail(w, 400, "请求格式不正确")
			return
		}
		server := defaultServer
		key := ""
		if s, ok := m["bark_server"].(string); ok {
			server = normalizeServer(s)
		}
		if s, ok := m["default_key"].(string); ok {
			key = strings.TrimSpace(s)
		}
		if _, err := a.store.Mutate(func(c *Config) {
			c.BarkServer = server
			c.DefaultKey = key
		}); err != nil {
			fail(w, 500, "保存失败："+err.Error())
			return
		}
		logf("全局设置已更新：%s", server)
		okState(w, a)

	case p == "/api/tasks" && post:
		m, err := decodeMap(r)
		if err != nil {
			fail(w, 400, "请求格式不正确")
			return
		}
		var created *Task
		_, err = a.store.Mutate(func(c *Config) {
			t := &Task{Enabled: true, Level: "active"}
			applyMap(t, m)
			t.resolveCountdown(time.Now())
			t.normalize()
			t.ID = newID(*c)
			t.Created = time.Now().Format(tsLayout)
			c.Tasks = append(c.Tasks, t)
			created = t
		})
		if err != nil {
			fail(w, 500, "保存失败："+err.Error())
			return
		}
		if created != nil {
			logf("新建任务：%s（%s）", created.Name, created.Schedule.Type)
		}
		okState(w, a)

	case strings.HasPrefix(p, "/api/tasks/") && (post || r.Method == http.MethodDelete):
		id := strings.TrimPrefix(p, "/api/tasks/")
		if id == "" {
			fail(w, 400, "缺少任务 ID")
			return
		}
		if r.Method == http.MethodDelete {
			a.deleteTask(w, id)
			return
		}
		m, err := decodeMap(r)
		if err != nil {
			fail(w, 400, "请求格式不正确")
			return
		}
		var exists bool
		_, err = a.store.Mutate(func(c *Config) {
			t := findTask(c, id)
			if t == nil {
				return
			}
			exists = true
			applyMap(t, m)
			t.resolveCountdown(time.Now())
			t.normalize()
		})
		if err != nil {
			fail(w, 500, "保存失败："+err.Error())
			return
		}
		if !exists {
			fail(w, 404, "任务不存在")
			return
		}
		okState(w, a)

	case strings.HasPrefix(p, "/api/run/") && post:
		id := strings.TrimPrefix(p, "/api/run/")
		cfg := a.store.View()
		t := findTask(&cfg, id)
		if t == nil {
			fail(w, 404, "任务不存在")
			return
		}
		okPush, msg := a.runTask(t, "手动")
		writeJSON(w, 200, map[string]interface{}{"ok": okPush, "message": msg, "state": a.snapshot()})

	case strings.HasPrefix(p, "/api/delete/") && post:
		a.deleteTask(w, strings.TrimPrefix(p, "/api/delete/"))

	case p == "/api/recipients" && post:
		m, err := decodeMap(r)
		if err != nil {
			fail(w, 400, "请求格式不正确")
			return
		}
		var created *Recipient
		_, err = a.store.Mutate(func(c *Config) {
			rec := &Recipient{Created: time.Now().Format(tsLayout)}
			applyRecipient(rec, m)
			rec.ID = newRecipientID(*c)
			rec.normalize()
			c.Recipients = append(c.Recipients, rec)
			created = rec
		})
		if err != nil {
			fail(w, 500, "保存失败："+err.Error())
			return
		}
		if created != nil {
			logf("新增接收设备：%s", created.Name)
		}
		okState(w, a)

	case strings.HasPrefix(p, "/api/recipients/") && (post || r.Method == http.MethodDelete):
		rest := strings.TrimPrefix(p, "/api/recipients/")
		id := rest
		isTest := false
		if strings.HasSuffix(rest, "/test") {
			id = strings.TrimSuffix(rest, "/test")
			isTest = true
		}
		id = strings.TrimSuffix(id, "/")
		if strings.TrimSpace(id) == "" {
			fail(w, 400, "缺少设备 ID")
			return
		}

		if r.Method == http.MethodDelete && !isTest {
			a.deleteRecipient(w, id)
			return
		}

		m, err := decodeMap(r)
		if err != nil {
			fail(w, 400, "请求格式不正确")
			return
		}

		if isTest {
			cfg := a.store.View()
			rec := findRecipient(&cfg, id)
			if rec == nil {
				fail(w, 404, "设备不存在")
				return
			}
			okPush, msg := barkPush(rec.Server, rec.Key, "Bark 定时推送 · 测试", "这条消息来自飞牛 NAS，说明这台设备的地址和 Key 都能用。", "active", "", "", "", 0)
			result := "成功：" + msg
			if !okPush {
				result = "失败：" + msg
			}
			_, _ = a.store.Mutate(func(c *Config) {
				addHistory(c, History{
					Time:      time.Now().Format(tsLayout),
					Task:      "测试推送",
					Title:     "Bark 定时推送 · 测试",
					Body:      "这条消息来自飞牛 NAS，说明这台设备的地址和 Key 都能用。",
					Level:     "active",
					Recipient: rec.Name,
					OK:        okPush,
					Message:   msg,
					Reason:    "测试",
				})
			})
			logf("测试推送 -> %s：%s", rec.Name, result)
			writeJSON(w, 200, map[string]interface{}{"ok": okPush, "message": msg, "state": a.snapshot()})
			return
		}

		var exists bool
		_, err = a.store.Mutate(func(c *Config) {
			rec := findRecipient(c, id)
			if rec == nil {
				return
			}
			exists = true
			applyRecipient(rec, m)
			rec.normalize()
		})
		if err != nil {
			fail(w, 500, "保存失败："+err.Error())
			return
		}
		if !exists {
			fail(w, 404, "设备不存在")
			return
		}
		okState(w, a)

	case p == "/api/test" && post:
		m, err := decodeMap(r)
		if err != nil {
			fail(w, 400, "请求格式不正确")
			return
		}
		cfg := a.store.View()
		server, _ := m["server"].(string)
		key, _ := m["key"].(string)
		title, _ := m["title"].(string)
		body, _ := m["body"].(string)
		level, _ := m["level"].(string)
		if strings.TrimSpace(server) == "" {
			server = cfg.BarkServer
		}
		if strings.TrimSpace(key) == "" {
			key = cfg.DefaultKey
		}
		if title == "" {
			title = "Bark 定时推送 · 测试"
		}
		if body == "" {
			body = "如果你看到这条消息，说明 NAS 已经能推送到手机了。"
		}
		okPush, msg := barkPush(server, key, title, body, level, "", "", "", 0)
		result := "成功：" + msg
		if !okPush {
			result = "失败：" + msg
		}
		_, _ = a.store.Mutate(func(c *Config) {
			addHistory(c, History{
				Time:    time.Now().Format(tsLayout),
				Task:    "测试推送",
				Title:   title,
				Body:    body,
				Level:   level,
				OK:      okPush,
				Message: msg,
				Reason:  "测试",
			})
		})
		logf("测试推送 -> %s", result)
		writeJSON(w, 200, map[string]interface{}{"ok": okPush, "message": msg, "state": a.snapshot()})

	case p == "/api/history/clear" && post:
		_, err := a.store.Mutate(func(c *Config) { c.History = []History{} })
		if err != nil {
			fail(w, 500, "清空失败："+err.Error())
			return
		}
		okState(w, a)

	default:
		fail(w, 404, "接口不存在")
	}
}

func (a *App) deleteTask(w http.ResponseWriter, id string) {
	if strings.TrimSpace(id) == "" {
		fail(w, 400, "缺少任务 ID")
		return
	}
	var exists bool
	var name string
	_, err := a.store.Mutate(func(c *Config) {
		for i, t := range c.Tasks {
			if t != nil && t.ID == id {
				exists = true
				name = t.Name
				c.Tasks = append(c.Tasks[:i], c.Tasks[i+1:]...)
				return
			}
		}
	})
	if err != nil {
		fail(w, 500, "删除失败："+err.Error())
		return
	}
	if !exists {
		fail(w, 404, "任务不存在")
		return
	}
	logf("删除任务：%s", name)
	okState(w, a)
}

var mimeTypes = map[string]string{
	".html":  "text/html; charset=utf-8",
	".css":   "text/css; charset=utf-8",
	".js":    "application/javascript; charset=utf-8",
	".json":  "application/json; charset=utf-8",
	".png":   "image/png",
	".jpg":   "image/jpeg",
	".svg":   "image/svg+xml",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
}

// serveStatic 只从 www 目录里取文件，且挡住任何 ../ 穿越。
func (a *App) serveStatic(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(r.URL.Path, "/")
	if rel == "" {
		rel = "index.html"
	}
	clean := filepath.Clean("/" + rel)
	full := filepath.Join(a.wwwDir, filepath.FromSlash(clean))
	root, err := filepath.Abs(a.wwwDir)
	if err != nil {
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	}
	abs, err := filepath.Abs(full)
	if err != nil || !strings.HasPrefix(abs, root+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	if ct, ok := mimeTypes[strings.ToLower(filepath.Ext(abs))]; ok {
		w.Header().Set("Content-Type", ct)
	}
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFile(w, r, abs)
}
