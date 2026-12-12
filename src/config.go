package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Schedule 描述任务的重复规则。字段名与 JSON 键跟旧版（Python）保持一致，
// 老用户升级上来配置可以直接沿用。
type Schedule struct {
	Type     string `json:"type"`     // daily / weekly / once / interval
	Time     string `json:"time"`     // HH:MM
	Weekdays []int  `json:"weekdays"` // 0=周一 … 6=周日
	Datetime string `json:"datetime"` // 仅一次性任务：YYYY-MM-DD HH:MM
	Minutes  int    `json:"minutes"`  // 间隔任务的分钟数
	Start    string `json:"start"`    // 间隔任务的起点
}

type Task struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Server       string   `json:"server"`
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Body         string   `json:"body"`
	Level        string   `json:"level"`
	Group        string   `json:"group"`
	Sound        string   `json:"sound"`
	Icon         string   `json:"icon"`
	Schedule     Schedule `json:"schedule"`
	Created      string   `json:"created"`
	LastRun      string   `json:"last_run"`
	LastResult   string   `json:"last_result"`
	LastResultOK bool     `json:"last_result_ok"`
}

// taskView 是返回给前端的结构：在任务本体上多一个算出来的 next_run，
// 但不会写回配置文件。
type taskView struct {
	*Task
	NextRun string `json:"next_run"`
}

type History struct {
	Time    string `json:"time"`
	Task    string `json:"task"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Level   string `json:"level"`
	OK      bool   `json:"ok"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
}

type Config struct {
	BarkServer string    `json:"bark_server"`
	DefaultKey string    `json:"default_key"`
	Tasks      []*Task   `json:"tasks"`
	History    []History `json:"history"`
}

const (
	defaultServer = "https://api.day.app"
	historyLimit  = 120
	// 错过太久就不再补推，避免开机后收到一堆过期的提醒
	graceWindow = 6 * time.Hour
)

var levels = []string{"active", "timeSensitive", "passive", "critical"}

func validLevel(l string) bool {
	for _, v := range levels {
		if v == l {
			return true
		}
	}
	return false
}

func trimLimit(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// normalize 把用户输入收敛到合法范围，防止脏数据把调度算崩。
func (t *Task) normalize() {
	t.Name = trimLimit(t.Name, 60)
	if t.Name == "" {
		t.Name = "未命名任务"
	}
	t.Server = strings.TrimSpace(t.Server)
	t.Key = strings.TrimSpace(t.Key)
	t.Title = trimLimit(t.Title, 120)
	t.Body = trimLimit(t.Body, 2000)
	t.Group = trimLimit(t.Group, 60)
	t.Sound = trimLimit(t.Sound, 60)
	t.Icon = trimLimit(t.Icon, 300)
	if !validLevel(t.Level) {
		t.Level = "active"
	}

	s := &t.Schedule
	switch s.Type {
	case "daily", "weekly", "once", "interval":
	default:
		s.Type = "daily"
	}
	if s.Time == "" {
		s.Time = "09:00"
	}
	if s.Minutes < 1 {
		s.Minutes = 60
	}
	seen := make(map[int]bool, len(s.Weekdays))
	wd := make([]int, 0, len(s.Weekdays))
	for _, d := range s.Weekdays {
		if d >= 0 && d <= 6 && !seen[d] {
			seen[d] = true
			wd = append(wd, d)
		}
	}
	sort.Ints(wd)
	s.Weekdays = wd
}

func (c Config) clone() Config {
	n := Config{BarkServer: c.BarkServer, DefaultKey: c.DefaultKey}
	n.Tasks = make([]*Task, 0, len(c.Tasks))
	for _, t := range c.Tasks {
		if t == nil {
			continue
		}
		cp := *t
		cp.Schedule.Weekdays = make([]int, len(t.Schedule.Weekdays))
		copy(cp.Schedule.Weekdays, t.Schedule.Weekdays)
		n.Tasks = append(n.Tasks, &cp)
	}
	n.History = make([]History, len(c.History))
	copy(n.History, c.History)
	return n
}

// Store 负责配置的读写，所有访问都走它，避免并发改文件。
type Store struct {
	mu   sync.Mutex
	path string
	cfg  Config
}

func NewStore(path string) *Store {
	s := &Store{path: path}
	s.cfg = Config{BarkServer: defaultServer, Tasks: []*Task{}, History: []History{}}
	if err := s.load(); err != nil {
		logf("读取配置失败，使用默认配置：%v", err)
	}
	return s
}

func (s *Store) load() error {
	b, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.saveLocked()
		}
		return err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return err
	}
	if c.BarkServer == "" {
		c.BarkServer = defaultServer
	}
	if c.Tasks == nil {
		c.Tasks = []*Task{}
	}
	if c.History == nil {
		c.History = []History{}
	}
	for _, t := range c.Tasks {
		if t != nil {
			t.normalize()
		}
	}
	s.cfg = c
	return nil
}

func (s *Store) saveLocked() error {
	if dir := filepath.Dir(s.path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, 0o600); err != nil {
		// 非致命，继续
		_ = err
	}
	return os.Rename(tmp, s.path)
}

// View 返回配置快照，调用方可以随便改，不影响存储。
func (s *Store) View() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg.clone()
}

// Mutate 在锁内修改配置并落盘，返回修改后的快照。
func (s *Store) Mutate(fn func(*Config)) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	err := s.saveLocked()
	return s.cfg.clone(), err
}

func addHistory(c *Config, h History) {
	c.History = append([]History{h}, c.History...)
	if len(c.History) > historyLimit {
		c.History = c.History[:historyLimit]
	}
}
