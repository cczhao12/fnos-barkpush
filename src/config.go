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
	Type     string `json:"type"`           // daily / weekly / monthly / once / interval
	Time     string `json:"time"`           // HH:MM
	Weekdays []int  `json:"weekdays"`       // 0=周一 … 6=周日
	DOM      int    `json:"dom"`            // 仅每月任务：几号（1–31，短月按月末算）；老字段，取 DOMs 的第一个
	DOMs     []int  `json:"doms,omitempty"` // 仅每月任务：多选几号（1–31）；为空时回退到 DOM
	Datetime string `json:"datetime"`       // 仅单次任务：YYYY-MM-DD HH:MM
	Minutes  int    `json:"minutes"`        // 间隔任务的分钟数；倒计时任务换算成单次前是「分」
	Start    string `json:"start"`          // 间隔任务的起点
	Hours    int    `json:"hours"`          // 仅倒计时任务：几小时后（保存时折算成单次）
}

type Task struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	RecipientID  string   `json:"recipient_id"`
	Server       string   `json:"server"`
	Key          string   `json:"key"`
	Title        string   `json:"title"`
	Body         string   `json:"body"`
	Level        string   `json:"level"`
	Group        string   `json:"group"`
	Sound        string   `json:"sound"`
	Volume       int      `json:"volume"`
	Icon         string   `json:"icon"`
	Schedule     Schedule `json:"schedule"`
	Created      string   `json:"created"`
	LastRun      string   `json:"last_run"`
	LastResult   string   `json:"last_result"`
	LastResultOK bool     `json:"last_result_ok"`
	// Finished 表示单次任务已经推完、自动停用，界面上归到「已终止」
	Finished bool `json:"finished"`
}

// Recipient 是一台接收设备：一个人的 Bark 服务器地址 + 设备 Key。
// 存成列表后，建任务时只要挑名字，不用每次手输。
type Recipient struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Server  string `json:"server"`
	Key     string `json:"key"`
	Created string `json:"created"`
}

// taskView 是返回给前端的结构：在任务本体上多算一个 next_run 和收件人名字，
// 但不会写回配置文件。
type taskView struct {
	*Task
	NextRun       string `json:"next_run"`
	RecipientName string `json:"recipient_name"`
}

type History struct {
	Time      string `json:"time"`
	Task      string `json:"task"`
	Title     string `json:"title"`
	Body      string `json:"body"`
	Level     string `json:"level"`
	Recipient string `json:"recipient"`
	OK        bool   `json:"ok"`
	Message   string `json:"message"`
	Reason    string `json:"reason"`
}

type Config struct {
	BarkServer string       `json:"bark_server"`
	DefaultKey string       `json:"default_key"`
	Recipients []*Recipient `json:"recipients"`
	Tasks      []*Task      `json:"tasks"`
	History    []History    `json:"history"`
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
// resolveCountdown 把「现在起 N 小时 M 分钟后推一次」折算成绝对时间的单次任务。
// 早点折算掉，调度器不必多一条分支，进程重启也不会把倒计时从头再数一遍。
func (t *Task) resolveCountdown(now time.Time) {
	s := &t.Schedule
	if s.Type != "countdown" {
		return
	}
	hours, minutes := s.Hours, s.Minutes
	if hours < 0 {
		hours = 0
	}
	if hours > 720 {
		hours = 720
	}
	if minutes < 0 {
		minutes = 0
	}
	if minutes > 59 {
		minutes = 59
	}
	total := hours*60 + minutes
	if total < 1 {
		total = 1
	}
	s.Type = "once"
	s.Datetime = now.Add(time.Duration(total) * time.Minute).Truncate(time.Second).Format("2006-01-02 15:04:05")
	s.Hours = 0
	s.Minutes = 0
}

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
	if t.Volume < 0 {
		t.Volume = 0
	}
	if t.Volume > 10 {
		t.Volume = 10
	}
	t.Icon = trimLimit(t.Icon, 300)
	if !validLevel(t.Level) {
		t.Level = "active"
	}

	s := &t.Schedule
	switch s.Type {
	case "daily", "weekly", "monthly", "once", "interval":
	default:
		s.Type = "daily"
	}
	if s.DOM < 1 {
		s.DOM = 1
	}
	if s.DOM > 31 {
		s.DOM = 31
	}
	// 每月多选日期：收进 1–31、去重、排序；同时让老字段 DOM 跟第一个走，
	// 旧版界面/卡片读 DOM 时至少还能显示一个合法日期。
	if len(s.DOMs) > 0 {
		seenDom := make(map[int]bool, len(s.DOMs))
		doms := make([]int, 0, len(s.DOMs))
		for _, d := range s.DOMs {
			if d >= 1 && d <= 31 && !seenDom[d] {
				seenDom[d] = true
				doms = append(doms, d)
			}
		}
		sort.Ints(doms)
		if len(doms) > 0 {
			s.DOMs = doms
			s.DOM = doms[0]
		} else {
			s.DOMs = nil
		}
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
	n.Recipients = make([]*Recipient, 0, len(c.Recipients))
	for _, r := range c.Recipients {
		if r == nil {
			continue
		}
		cp := *r
		n.Recipients = append(n.Recipients, &cp)
	}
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
	s.cfg = Config{
		BarkServer: defaultServer,
		Recipients: []*Recipient{},
		Tasks:      []*Task{},
		History:    []History{},
	}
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
	if c.Recipients == nil {
		c.Recipients = []*Recipient{}
	}
	migrated := false
	// 老版本只有一组全局地址 + Key，升级时把它变成本地设备列表里的第一台
	if len(c.Recipients) == 0 && (strings.TrimSpace(c.DefaultKey) != "" || normalizeServer(c.BarkServer) != defaultServer) {
		c.Recipients = append(c.Recipients, &Recipient{
			ID:      "r1",
			Name:    "我的 iPhone",
			Server:  c.BarkServer,
			Key:     c.DefaultKey,
			Created: time.Now().Format(tsLayout),
		})
		migrated = true
	}
	for _, r := range c.Recipients {
		if r != nil {
			r.normalize()
		}
	}
	for _, t := range c.Tasks {
		if t == nil {
			continue
		}
		t.normalize()
		// 旧数据没有 finished 字段：单次任务推过且已经关掉，就是「已终止」而不是「已暂停」
		if t.Schedule.Type == "once" && !t.Enabled && !t.Finished && t.LastRun != "" {
			t.Finished = true
		}
	}
	s.cfg = c
	if migrated {
		logf("检测到旧版单一地址配置，已转换为接收设备列表")
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.saveLocked()
	}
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

func (r *Recipient) normalize() {
	r.ID = strings.TrimSpace(r.ID)
	r.Name = trimLimit(r.Name, 30)
	if r.Name == "" {
		r.Name = "未命名设备"
	}
	r.Server = normalizeServer(r.Server)
	r.Key = strings.TrimSpace(r.Key)
	if r.Created == "" {
		r.Created = time.Now().Format(tsLayout)
	}
}

func findRecipient(c *Config, id string) *Recipient {
	if strings.TrimSpace(id) == "" {
		return nil
	}
	for _, r := range c.Recipients {
		if r != nil && r.ID == id {
			return r
		}
	}
	return nil
}

// resolveTarget 决定这次推送到底发给谁：
// 任务选中的设备 > 任务里单独填的地址/Key > 设备列表第一台 > 全局默认。
func resolveTarget(c *Config, t *Task) (server, key, name string) {
	if r := findRecipient(c, t.RecipientID); r != nil {
		return r.Server, r.Key, r.Name
	}
	if strings.TrimSpace(t.Server) != "" || strings.TrimSpace(t.Key) != "" {
		s := t.Server
		if strings.TrimSpace(s) == "" {
			s = c.BarkServer
		}
		k := t.Key
		if strings.TrimSpace(k) == "" {
			k = c.DefaultKey
		}
		return s, k, "自定义地址"
	}
	if len(c.Recipients) > 0 && c.Recipients[0] != nil {
		r := c.Recipients[0]
		return r.Server, r.Key, r.Name
	}
	return c.BarkServer, c.DefaultKey, "默认地址"
}
