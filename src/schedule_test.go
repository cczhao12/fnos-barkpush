package main

import (
	"strings"
	"testing"
	"time"
)

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.ParseInLocation(tsLayout, s, time.Local)
	if err != nil {
		t.Fatalf("解析时间失败 %s: %v", s, err)
	}
	return v
}

func TestNextOccurrence(t *testing.T) {
	// 2026-12-12 是周六（本应用约定 0=周一 … 5=周六 … 6=周日）
	now := mustTime(t, "2026-12-12 11:20:00")

	cases := []struct {
		name string
		task *Task
		want string
		has  bool
	}{
		{
			name: "每天还没到点",
			task: &Task{Schedule: Schedule{Type: "daily", Time: "23:00"}},
			want: "2026-12-12 23:00:00", has: true,
		},
		{
			name: "每天已过点顺延到明天",
			task: &Task{Schedule: Schedule{Type: "daily", Time: "08:00"}},
			want: "2026-12-13 08:00:00", has: true,
		},
		{
			name: "每周一三五取最近的周一",
			task: &Task{Schedule: Schedule{Type: "weekly", Time: "20:00", Weekdays: []int{0, 2, 4}}},
			want: "2026-12-14 20:00:00", has: true,
		},
		{
			name: "每周包含今天但时间已过",
			task: &Task{Schedule: Schedule{Type: "weekly", Time: "09:00", Weekdays: []int{5}}},
			want: "2026-12-19 09:00:00", has: true,
		},
		{
			name: "每周一天都没选",
			task: &Task{Schedule: Schedule{Type: "weekly", Time: "09:00"}},
			want: "", has: false,
		},
		{
			name: "一次性任务",
			task: &Task{Schedule: Schedule{Type: "once", Datetime: "2026-12-20 08:30"}},
			want: "2026-12-20 08:30:00", has: true,
		},
		{
			name: "一次性任务已过",
			task: &Task{Schedule: Schedule{Type: "once", Datetime: "2026-12-01 08:30"}},
			want: "", has: false,
		},
		{
			name: "每月 20 号还没到",
			task: &Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOM: 20}},
			want: "2026-12-20 09:00:00", has: true,
		},
		{
			name: "每月 1 号已过，顺延到下个月",
			task: &Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOM: 1}},
			want: "2027-01-01 09:00:00", has: true,
		},
		{
			name: "每月 31 号，2 月按月末算",
			task: &Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOM: 31}},
			want: "2026-12-31 09:00:00", has: true,
		},
		{
			name: "间隔任务从创建时间起算",
			task: &Task{
				Created:  "2026-12-12 11:00:00",
				Schedule: Schedule{Type: "interval", Minutes: 10},
			},
			want: "2026-12-12 11:30:00", has: true,
		},
	}

	for _, c := range cases {
		got, ok := nextOccurrence(c.task, now)
		if ok != c.has {
			t.Errorf("%s: 可用性不符，got %v want %v", c.name, ok, c.has)
			continue
		}
		if ok && got.Format(tsLayout) != c.want {
			t.Errorf("%s: got %s want %s", c.name, got.Format(tsLayout), c.want)
		}
	}
}

func TestPrevOccurrence(t *testing.T) {
	now := mustTime(t, "2026-12-12 11:20:00")

	// 今天 08:00 已过 -> 最近一次应是今天 08:00
	prev, ok := prevOccurrence(&Task{Schedule: Schedule{Type: "daily", Time: "08:00"}}, now)
	if !ok || prev.Format(tsLayout) != "2026-12-12 08:00:00" {
		t.Fatalf("每天任务最近一次计算错误：%v %v", prev, ok)
	}

	// 每天 23:00 还没到 -> 最近一次应是昨天 23:00
	prev, ok = prevOccurrence(&Task{Schedule: Schedule{Type: "daily", Time: "23:00"}}, now)
	if !ok || prev.Format(tsLayout) != "2026-12-11 23:00:00" {
		t.Fatalf("每天任务跨天回退错误：%v %v", prev, ok)
	}

	// 每月 5 号：本月已过，最近一次应是本月 5 号
	prev, ok = prevOccurrence(&Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOM: 5}}, now)
	if !ok || prev.Format(tsLayout) != "2026-12-05 09:00:00" {
		t.Fatalf("每月任务最近一次计算错误：%v %v", prev, ok)
	}

	// 每月 20 号：本月还没到，最近一次应是上月 20 号
	prev, ok = prevOccurrence(&Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOM: 20}}, now)
	if !ok || prev.Format(tsLayout) != "2026-11-20 09:00:00" {
		t.Fatalf("每月任务回退到上月错误：%v %v", prev, ok)
	}

	// 间隔任务：刚建好时不应立刻触发
	_, ok = prevOccurrence(&Task{
		Created:  "2026-12-12 11:19:00",
		Schedule: Schedule{Type: "interval", Minutes: 10},
	}, now)
	if ok {
		t.Fatal("间隔任务刚创建就判为可推送")
	}

	// 间隔任务：超过一个间隔后应可触发
	prev, ok = prevOccurrence(&Task{
		Created:  "2026-12-12 10:00:00",
		Schedule: Schedule{Type: "interval", Minutes: 10},
	}, now)
	if !ok || prev.Format(tsLayout) != "2026-12-12 11:20:00" {
		t.Fatalf("间隔任务最近一次计算错误：%v %v", prev, ok)
	}
}

func TestMonthlyShortMonth(t *testing.T) {
	// 2027-02-15 看「每月 31 号」下一次：2 月只有 28 天，应落在 2 月 28 日
	now := mustTime(t, "2027-02-15 10:00:00")
	got, ok := nextOccurrence(&Task{Schedule: Schedule{Type: "monthly", Time: "08:00", DOM: 31}}, now)
	if !ok || got.Format(tsLayout) != "2027-02-28 08:00:00" {
		t.Fatalf("短月收敛错误：%v %v", got, ok)
	}
	// 闰年 2028-02 有 29 天
	now = mustTime(t, "2028-02-15 10:00:00")
	got, ok = nextOccurrence(&Task{Schedule: Schedule{Type: "monthly", Time: "08:00", DOM: 31}}, now)
	if !ok || got.Format(tsLayout) != "2028-02-29 08:00:00" {
		t.Fatalf("闰年收敛错误：%v %v", got, ok)
	}
}

func TestResolveCountdown(t *testing.T) {
	now := mustTime(t, "2026-12-12 11:20:00")

	// 2 小时 30 分后 -> 折算成单次 13:50
	task := &Task{Schedule: Schedule{Type: "countdown", Hours: 2, Minutes: 30}}
	task.resolveCountdown(now)
	task.normalize()
	if task.Schedule.Type != "once" {
		t.Fatalf("倒计时应折算成 once，得到 %q", task.Schedule.Type)
	}
	if task.Schedule.Datetime != "2026-12-12 13:50:00" {
		t.Fatalf("倒计时时间算错：%q", task.Schedule.Datetime)
	}
	if task.Schedule.Hours != 0 {
		t.Fatalf("折算后 hours 应清零，得到 %d", task.Schedule.Hours)
	}

	// 0 小时 0 分钟 -> 至少 1 分钟
	task = &Task{Schedule: Schedule{Type: "countdown"}}
	task.resolveCountdown(now)
	if task.Schedule.Datetime != "2026-12-12 11:21:00" {
		t.Fatalf("0 倒计时应兜底 1 分钟，得到 %q", task.Schedule.Datetime)
	}

	// 越界值收敛：1000 小时 90 分 -> 720 小时 59 分
	task = &Task{Schedule: Schedule{Type: "countdown", Hours: 1000, Minutes: 90}}
	task.resolveCountdown(now)
	at, _ := parseDateTime(task.Schedule.Datetime)
	if at.IsZero() || at.Before(now.Add(719*time.Hour)) {
		t.Fatalf("越界倒计时应收敛到 720 小时内：%q", task.Schedule.Datetime)
	}

	// 折算后的任务，下一次触发就是那个时间点
	next, ok := nextOccurrence(task, now)
	if !ok || next.Format(tsLayout) != task.Schedule.Datetime {
		t.Fatalf("倒计时折算后的下次触发不对：%v %v", next, ok)
	}

	// 非倒计时任务不该被改动
	task = &Task{Schedule: Schedule{Type: "daily", Time: "08:00"}}
	task.resolveCountdown(now)
	if task.Schedule.Type != "daily" || task.Schedule.Datetime != "" {
		t.Fatalf("resolveCountdown 不该动其它类型：%+v", task.Schedule)
	}
}

func TestNormalize(t *testing.T) {
	task := &Task{
		Name:     "   ",
		Level:    "bogus",
		Schedule: Schedule{Type: "weird", Weekdays: []int{9, 3, 3, -1, 1}},
	}
	task.normalize()

	if task.Name == "" {
		t.Error("空名称没有被兜底")
	}
	if task.Level != "active" {
		t.Errorf("非法 level 没有被兜底：%s", task.Level)
	}
	if task.Schedule.Type != "daily" {
		t.Errorf("非法调度类型没有被兜底：%s", task.Schedule.Type)
	}
	if len(task.Schedule.Weekdays) != 2 {
		t.Errorf("星期去重/越界处理错误：%v", task.Schedule.Weekdays)
	}
	for _, d := range task.Schedule.Weekdays {
		if d < 0 || d > 6 {
			t.Errorf("星期越界：%v", task.Schedule.Weekdays)
		}
	}
}

func TestRenderTemplate(t *testing.T) {
	out := renderTemplate("{{date}}|{{time}}|{{weekday}}")
	if len(out) < 10 || !strings.Contains(out, "星期") {
		t.Fatalf("占位符替换异常：%s", out)
	}
}

func TestMonthlyMultiDays(t *testing.T) {
	// 每月 1、15 号，时间 09:00；12-10 10:00 看下一次 -> 12-15 09:00
	now := mustTime(t, "2026-12-10 10:00:00")
	tk := &Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOMs: []int{15, 1}}}
	got, ok := nextOccurrence(tk, now)
	if !ok || got.Format(tsLayout) != "2026-12-15 09:00:00" {
		t.Fatalf("多选下一次错误：%v %v", got, ok)
	}
	// 12-15 10:00 -> 下个月（2027-01-01 09:00），跨年
	now = mustTime(t, "2026-12-15 10:00:00")
	got, ok = nextOccurrence(tk, now)
	if !ok || got.Format(tsLayout) != "2027-01-01 09:00:00" {
		t.Fatalf("多选跨月错误：%v %v", got, ok)
	}
	// 12-15 08:59 -> 当天 09:00
	now = mustTime(t, "2026-12-15 08:59:00")
	got, ok = nextOccurrence(tk, now)
	if !ok || got.Format(tsLayout) != "2026-12-15 09:00:00" {
		t.Fatalf("多选当天错误：%v %v", got, ok)
	}
	// 最近一次（<= now）
	prev, ok := prevOccurrence(tk, mustTime(t, "2026-12-20 00:00:00"))
	if !ok || prev.Format(tsLayout) != "2026-12-15 09:00:00" {
		t.Fatalf("多选最近一次错误：%v %v", prev, ok)
	}
	// 31 号和 30 号在 2 月都收敛到 28 号，只应得到 28 号一次
	tk2 := &Task{Schedule: Schedule{Type: "monthly", Time: "08:00", DOMs: []int{30, 31}}}
	got, ok = nextOccurrence(tk2, mustTime(t, "2027-02-01 00:00:00"))
	if !ok || got.Format(tsLayout) != "2027-02-28 08:00:00" {
		t.Fatalf("短月去重错误：%v %v", got, ok)
	}
	// 多选且短月去重：2 月 28 日 08:00 之后再下一次应跳到 3 月 30 日，而不是又一天 28 号
	got, ok = nextOccurrence(tk2, mustTime(t, "2027-02-28 09:00:00"))
	if !ok || got.Format(tsLayout) != "2027-03-30 08:00:00" {
		t.Fatalf("短月之后下一次错误：%v %v", got, ok)
	}
}

func TestMonthlyLegacyDOM(t *testing.T) {
	// 老数据只有 dom、没有 doms，照旧工作
	tk := &Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOM: 20}}
	got, ok := nextOccurrence(tk, mustTime(t, "2026-12-10 10:00:00"))
	if !ok || got.Format(tsLayout) != "2026-12-20 09:00:00" {
		t.Fatalf("老 dom 回退错误：%v %v", got, ok)
	}
	// 交集：多选且 dom 不一致时以 doms 为准
	tk = &Task{Schedule: Schedule{Type: "monthly", Time: "09:00", DOM: 20, DOMs: []int{3, 5}}}
	got, ok = nextOccurrence(tk, mustTime(t, "2026-12-10 10:00:00"))
	if !ok || got.Format(tsLayout) != "2027-01-03 09:00:00" {
		t.Fatalf("doms 优先错误：%v %v", got, ok)
	}
}
