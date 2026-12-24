package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	tsLayout       = "2006-01-02 15:04:05"
	defaultPort    = 8317
	schedulerEvery = 15 * time.Second
)

var (
	buildVersion = "2.5.10"
	logMu        sync.Mutex
	logFile      *os.File
)

func logf(format string, args ...interface{}) {
	line := time.Now().Format(tsLayout) + " - " + fmt.Sprintf(format, args...)
	logMu.Lock()
	defer logMu.Unlock()
	if logFile != nil {
		_, _ = logFile.WriteString(line + "\n")
	}
	if os.Getenv("BARKPUSH_DEBUG") != "" {
		log.Println(line)
	}
}

func envOr(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// resolvePort 端口优先级：环境变量 > 安装向导写入的 settings.conf > 8317
func resolvePort(etcDir string) int {
	const minPort = 1024
	if v := strings.TrimSpace(os.Getenv("TRIM_SERVICE_PORT")); v != "" {
		if p, err := strconv.Atoi(v); err == nil && p >= minPort && p <= 65535 {
			return p
		}
	}
	if b, err := os.ReadFile(filepath.Join(etcDir, "settings.conf")); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if !strings.HasPrefix(line, "PORT") {
				continue
			}
			parts := strings.SplitN(line, "=", 2)
			if len(parts) != 2 {
				continue
			}
			if p, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil && p >= minPort && p <= 65535 {
				return p
			}
		}
	}
	return defaultPort
}

func resolveWWW(appDir, exeDir string) string {
	candidates := []string{
		os.Getenv("BARKPUSH_WWW"),
		filepath.Join(appDir, "www"),
		filepath.Join(exeDir, "www"),
		"/var/apps/barkpush/target/www",
	}
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if st, err := os.Stat(c); err == nil && st.IsDir() {
			return c
		}
	}
	return filepath.Join(appDir, "www")
}

type App struct {
	store   *Store
	wwwDir  string
	version string
}

// tick 一轮调度检查。返回是否有任务被触发，方便测试。
func (a *App) tick(now time.Time) {
	cfg := a.store.View()
	for _, t := range cfg.Tasks {
		if t == nil || !t.Enabled {
			continue
		}
		prev, ok := prevOccurrence(t, now)
		if !ok {
			continue
		}
		// 任务是在这个时间点之后才建好的，就不为它补推这一轮
		if created, has := parseDateTime(t.Created); has && created.After(prev) {
			continue
		}
		if last, has := parseDateTime(t.LastRun); has && !last.Before(prev) {
			continue
		}
		if now.Sub(prev) > graceWindow {
			stamp := now.Format(tsLayout)
			id := t.ID
			_, _ = a.store.Mutate(func(c *Config) {
				for _, x := range c.Tasks {
					if x.ID == id {
						x.LastRun = stamp
						x.LastResult = "错过推送时间，已跳过"
						x.LastResultOK = false
					}
				}
			})
			logf("跳过 %s：错过 %s", t.Name, prev.Format(tsLayout))
			continue
		}
		a.runTask(t, "定时")
	}
}

// runTask 执行一次推送。先落一条「推送中」占位，避免慢请求期间被重复触发。
func (a *App) runTask(t *Task, reason string) (bool, string) {
	now := time.Now()
	stamp := now.Format(tsLayout)

	_, _ = a.store.Mutate(func(c *Config) {
		for _, x := range c.Tasks {
			if x.ID == t.ID {
				x.LastRun = stamp
				x.LastResult = "推送中…"
				x.LastResultOK = false
			}
		}
	})

	cfg := a.store.View()
	server, key, recipientName := resolveTarget(&cfg, t)
	title := renderTemplate(t.Title)
	if title == "" {
		title = "Bark 定时推送"
	}
	body := renderTemplate(t.Body)

	var ok bool
	var msg string
	if reason == "定时" {
		// 定时任务没人盯着，失败后自动再试一次，避免一次上游抖动变成漏推
		ok, msg = barkPushRetry(server, key, title, body, t.Level, t.Group, t.Sound, t.Icon, t.Volume)
	} else {
		ok, msg = barkPush(server, key, title, body, t.Level, t.Group, t.Sound, t.Icon, t.Volume)
	}

	result := "成功：" + msg
	if !ok {
		result = "失败：" + msg
	}
	disableOnce := reason == "定时" && t.Schedule.Type == "once"

	_, _ = a.store.Mutate(func(c *Config) {
		for _, x := range c.Tasks {
			if x.ID != t.ID {
				continue
			}
			x.LastRun = stamp
			x.LastResult = result
			x.LastResultOK = ok
			if disableOnce {
				// 单次任务推完就自动收摊，界面归到「已终止」
				x.Enabled = false
				x.Finished = true
			}
		}
		if len([]rune(body)) > 200 {
			body = string([]rune(body)[:200])
		}
		addHistory(c, History{
			Time:      stamp,
			Task:      t.Name,
			Title:     title,
			Body:      body,
			Level:     t.Level,
			Recipient: recipientName,
			OK:        ok,
			Message:   msg,
			Reason:    reason,
		})
	})
	logf("推送[%s] %s -> %s", reason, t.Name, msg)
	return ok, msg
}

func (a *App) scheduler(ctx context.Context) {
	time.Sleep(3 * time.Second)
	ticker := time.NewTicker(schedulerEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			func() {
				defer func() {
					if r := recover(); r != nil {
						logf("调度异常：%v", r)
					}
				}()
				a.tick(time.Now())
			}()
		}
	}
}

func main() {
	appDir := envOr("TRIM_APPDEST", "/var/apps/barkpush/target")
	varDir := envOr("TRIM_PKGVAR", "/var/apps/barkpush/var")
	etcDir := envOr("TRIM_PKGETC", "/var/apps/barkpush/etc")
	version := envOr("TRIM_APPVER", buildVersion)

	if err := os.MkdirAll(varDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "无法创建数据目录 %s: %v\n", varDir, err)
	}
	if f, err := os.OpenFile(filepath.Join(varDir, "app.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
		logFile = f
		defer f.Close()
	}

	exe, _ := os.Executable()
	exeDir := filepath.Dir(exe)

	app := &App{
		store:   NewStore(filepath.Join(varDir, "config.json")),
		wwwDir:  resolveWWW(appDir, exeDir),
		version: version,
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go app.scheduler(ctx)

	port := resolvePort(etcDir)
	srv := &http.Server{
		Addr:              fmt.Sprintf("0.0.0.0:%d", port),
		Handler:           app,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		logf("收到退出信号，正在关闭…")
		shutCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = srv.Shutdown(shutCtx)
		cancel()
	}()

	logf("barkpush 已启动，监听 0.0.0.0:%d，界面目录 %s，数据目录 %s", port, app.wwwDir, varDir)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logf("服务启动失败：%v", err)
		fmt.Fprintf(os.Stderr, "服务启动失败（端口 %d 可能被占用）：%v\n", port, err)
		os.Exit(1)
	}
}
