# 交接书 · Bark 定时推送（飞牛 fnOS 应用）

> 读者：接手这个项目的 Agent。
> 目标：读完这一份，不改代码就能跑起来；改代码时知道该动哪个文件、不该碰什么；交付时按楠哥的规矩来。

最后更新：2026-12-24，对应 v2.5.11

---

## 0. 三十秒概览

一个跑在飞牛 NAS（目前只打 x86_64 / amd64 包）上的小应用：网页界面里填 Bark 的服务器地址、设备 Key、推送时间、推送内容、通知类型，到点由 NAS 自己把通知推到 iPhone。

- 仓库：https://github.com/cczhao12/fnos-barkpush（public，默认分支 `main`）
- 技术栈：Go 1.23 单 binary 后端 + 原生 HTML/CSS/JS 前端（无框架、无构建）+ bash 生命周期脚本，用官方 `fnpack` 打成 `.fpk`
- 发版：GitHub Actions 云编译，打 tag 自动出 Release 附件
- 最新版本：v2.5.11，只打 x86_64（amd64）：单个二进制约 5.8 MB，压进 `app.tgz` 后包体约 2.6 MB，前端和脚本加起来不到 100 KB

一句话记住形态：**NAS 上跑一个自包含的 HTTP 服务，浏览器只是它的脸。**

---

## 1. 和楠哥协作的规矩（先看这条，比代码重要）

这些是踩出来的，不是客套话。

1. **讨论 ≠ 动手。** 他说“你觉得这样改行不行”“能不能加个……”，默认只要方案和判断，不要直接 commit / 打 tag / 发 Release。改代码可以，但改完停在“工作区已改，等你说推送”。只有他明确说「推送」「发版」「推一个版本」，才走完整发版流程。这条已在记忆里，别自作聪明跳过。
2. **他会一小段一小段提需求。** 一次给 5–9 条零散改动是常态（“我想到哪说到哪”）。照单全改，改完逐条回话：哪条怎么实现的、哪里做了判断、哪里要问他。
3. **不确定就说不确定。** 他不会因为你答“这个我不确定”而不高兴，但会因为你编了一个看起来很像真的答案而不高兴。涉及 Bark / iOS 的能力边界，宁可说“以你手机上的菜单为准”。
4. **别做他不要的重构。** 他能接受“这里以后再优化”，不能接受“顺手把整个前端换成 Vue”。现在这套无框架前端是刻意的：NAS 上没有 Node，少一层构建就少一处会坏的地方。
5. **文案按他的口味写。** 全中文、口语、短句，像人说话，不要“赋能/一站式/极致体验”那套。界面上宁可用“到点自动推送”，也别写“定时任务调度引擎”。
6. **他关心“看得懂”。** 时间要显示成「今天 09:00」「明天 20:00」而不是 `2026-12-13 09:00`；危险的东西用红（紧急通知、失败），次要信息用灰。
7. **称呼他“楠哥”。** 他的设备：飞牛 NAS（x86）+ iPhone，Bark 用的是官方 `api.day.app`。
8. **数据类结论要给权威来源**（Apple 文档、Bark 官方仓库），不要拿博客当依据。这条是他明确要求过的。

---

## 2. 五分钟跑起来

本机环境（已具备，不用重新装）：Go 在 `/opt/go/bin/go`（1.23.0），`fnpack` 会在首次打包时自动下载到 `.tools/fnpack`。

```bash
cd barkpush

# 开发模式：直接编译并前台运行，界面 http://127.0.0.1:8317
./scripts/dev.sh

# 换端口 / 换数据目录
PORT=9000 DATA=.devdata ./scripts/dev.sh
```

`dev.sh` 会注入几个环境变量模拟 NAS 环境（`TRIM_APPDEST` / `TRIM_PKGVAR` / `TRIM_SERVICE_PORT`），数据落在 `.devdata/config.json`，删掉就是全新安装。

想验证“真的推到手机上”，最省事的办法是起一个假 Bark 服务，别拿真 Key 反复试：

```bash
# 一个把请求体写进日志的假服务，监听 127.0.0.1:18999
python3 - <<'EOF'
import json
from http.server import BaseHTTPRequestHandler, HTTPServer
class H(BaseHTTPRequestHandler):
    def do_POST(self):
        n=int(self.headers.get("Content-Length",0)); raw=self.rfile.read(n).decode()
        open("/tmp/mock_bark.log","a").write(raw+"\n")
        out=json.dumps({"code":200,"message":"success"}).encode()
        self.send_response(200); self.send_header("Content-Length",str(len(out))); self.end_headers(); self.wfile.write(out)
    def do_GET(self):
        open("/tmp/mock_bark.log","a").write("GET "+self.path+"\n")
        out=json.dumps({"code":200,"message":"success"}).encode()
        self.send_response(200); self.send_header("Content-Length",str(len(out))); self.end_headers(); self.wfile.write(out)
    def log_message(self,*a): pass
HTTPServer(("127.0.0.1",18999),H).serve_forever()
EOF
```

然后在界面里把设备地址填 `http://127.0.0.1:18999`、Key 随便填，点「测试」看 `/tmp/mock_bark.log` 里收到什么，就能看到真实请求长什么样。

---

## 3. 代码地图

```
barkpush/
├── src/                        Go 后端，单个 main 包，按职责分文件
│   ├── main.go        (281 行) 启动、端口解析、调度循环 tick/runTask、优雅退出
│   ├── config.go      (366 行) 数据模型、normalize 收敛、Store 读写（mutex + 临时文件改名）
│   ├── schedule.go    (220 行) prevOccurrence / nextOccurrence：每天·每周·每月·单次·间隔
│   ├── push.go        (175 行) Bark 请求：POST /push 为主，旧版 GET 路径做回退；30s 超时、定时失败重试
│   ├── push_test.go   (83 行) 超时下限、瞬断重试成功、持续失败只看服务端报错
│   ├── web.go         (621 行) 路由、JSON 响应、静态文件（带 ../ 穿越防护）
│   └── schedule_test.go(193 行) 时间计算单测（改调度必读）
├── fpk/                        飞牛应用包目录，fnpack 的输入
│   ├── manifest                应用身份：appname/version/端口/桌面入口/os_min_version
│   ├── ICON.PNG, ICON_256.PNG  64 / 256 图标（由 tools/make_icon.py 生成）
│   ├── config/{privilege,resource}
│   ├── wizard/{install,uninstall}  安装向导 JSON（端口）
│   ├── cmd/                    生命周期脚本：main(start/stop/status) + install/config/uninstall/upgrade 的 init/callback
│   └── app/
│       ├── server/             构建产物放这里（.gitignore 忽略，打包时生成）
│       ├── ui/{config,images}  桌面入口配置与图标
│       └── www/                前端：index.html / app.js / style.css / icon.png
├── scripts/build.sh            编译 amd64 → 校验 → fnpack build
├── scripts/dev.sh              本地直跑
├── tools/make_icon.py          图标生成（Pillow），改配色就改这里
├── .github/workflows/build.yml 云编译 + 打 tag 自动 Release
├── docs/screenshot-*.png       界面截图，README 里引用，改界面后要更新
├── README.md / CHANGELOG.md / LICENSE(MIT)
└── HANDOVER.md                 本文件
```

### 后端关键函数导航

| 想改什么 | 去哪 |
| --- | --- |
| 任务字段 / 校验 / 默认值 | `config.go:114` `(*Task).normalize` |
| 配置文件读写 | `config.go:212` `load` / `config.go:275` `saveLocked`（临时文件 + rename，权限 0600） |
| 决定“发给谁” | `config.go:346` `resolveTarget`（顺序见 §5.3） |
| 什么时候该推 | `schedule.go:113` `prevOccurrence`（调度器用）/ `:170` `nextOccurrence`（界面显示用） |
| 每月短月怎么算 | `schedule.go:69` `domOf` + `:80` `monthlyOccurrence` |
| 一分钟一轮的调度 | `main.go:101` `tick`（每 15 秒 tick 一次，判断“这一轮该不该发”） |
| 真正发一条 | `main.go:138` `runTask` |
| 请求 Bark 的报文 | `push.go:55` `barkPush` |
| 前端字段 → 后端字段 | `web.go:87` `applyMap`（**加字段一定要在这里登记，否则前端传了也不生效**） |
| 接口路由 | `web.go:287` `handleAPI` |

---

## 4. 数据模型

配置文件：`<var>/config.json`，权限 0600，结构：

```jsonc
{
  "bark_server": "https://api.day.app",   // 全局兜底，界面已不再让用户直接改
  "default_key": "",                       // 同上
  "recipients": [                          // 接收设备列表，界面上右侧那张卡
    { "id": "r1", "name": "我的 iPhone", "server": "https://api.day.app", "key": "xxxx", "created": "2026-12-12 10:00:00" }
  ],
  "tasks": [
    {
      "id": "t1797...",       // 毫秒时间戳生成，"t" 前缀
      "name": "每日喝水",
      "enabled": true,
      "finished": false,       // 仅单次任务用：推完自动置 true，界面归到「已终止」
      "recipient_id": "r1",    // 空 = 用列表第一台
      "server": "", "key": "",  // 任务级自定义，一般留空
      "title": "该喝水啦",
      "body": "支持 {{date}} {{time}} {{weekday}} {{host}}",
      "level": "active",       // active | timeSensitive | passive | critical
      "group": "",              // Bark 的分组，可空
      "sound": "",              // 提示音名字，可空
      "volume": 0,              // 0 = 不指定；1–10 只在 critical 生效
      "icon": "",
      "schedule": {
        "type": "monthly",       // daily | weekly | monthly | once | interval
        "time": "10:00",         // daily/weekly/monthly 用
        "weekdays": [0, 2],      // weekly 用，0=周一 … 6=周日（不是 Go 的 0=周日！）
        "dom": 1,                // monthly 用，1–31，短月按月末算（老字段，取 doms[0]）
        "doms": [1, 15],         // monthly 用，多选日期，去重排序；为空时回退到 dom
        "datetime": "2026-12-20 08:30",  // once 用
        "minutes": 60,           // interval 用
        "start": ""              // interval 的起点，空则用 created
      },
      "created": "2026-12-12 13:00:00",
      "last_run": "", "last_result": "", "last_result_ok": false
    }
  ],
  "history": [ { "time": "...", "task": "...", "title": "...", "body": "...", "level": "active",
                 "recipient": "我的 iPhone", "ok": true, "message": "success", "reason": "定时" } ]
}
```

约定：

- **星期用 0=周一 … 6=周日**，Go 的 `time.Weekday` 是 0=周日，`schedule.go:11 weekdayMon` 负责转换。新增任何和星期相关的逻辑，先想清楚用哪套。
- 时间一律 `2006-01-02 15:04:05`（`tsLayout`）字符串，本地时区，不带时区后缀。
- `history` 只留最近 120 条（`historyLimit`），新的插在队首。
- 旧版本（v1.x / v2.0）只有全局 `bark_server`+`default_key`，`config.go:212` 的 `load` 会自动迁成设备列表第一台「我的 iPhone」。**别删这段迁移逻辑**，老用户升级靠它。
- `finished` 是 v2.5 新增，老数据没有这个字段：`load` 里用「once + 已关闭 + 有 last_run」兜底推断，前端 `isFinished()` 里也留了同样的兜底。

---

## 5. 调度与推送语义

### 5.1 调度器怎么转

- 每 **15 秒** tick 一次（`schedulerEvery`），启动后先等 3 秒。
- 每个 tick 对每个启用的任务算 `prevOccurrence(now)` = “最近一个本该触发的时刻”，然后三道闸：
  1. 任务创建时间晚于这个时刻 → 不为它补推（避免刚建好就收到一条）；
  2. `last_run >= prev` → 这一轮已经发过，跳过；
  3. `now - prev > 6 小时`（`graceWindow`）→ 标记「错过推送时间，已跳过」，**不补推**（NAS 关机两天再开机，不会一次炸出十几条）。
- 过闸就 `runTask`。

### 5.2 周期的定义（改这里务必补单测）

> `countdown`（倒计时）不是独立的调度类型：`Task.resolveCountdown(now)` 在两条保存路径里（新建 / 编辑）把它折算成绝对时间的 `once` 再落盘，调度器、`nextOccurrence` 都不用管它。这样进程重启不会把倒计时从头再数，配置里也永远只有 `once`。

| type | 触发时刻 | 边界 |
| --- | --- | --- |
| `daily` | 每天 HH:MM | 今天已过就顺延到明天 |
| `weekly` | 选中星期几的 HH:MM | 一天都没选 → 没有下次（界面会拦住） |
| `monthly` | 每月 `doms`（多选，老数据回退到 `dom`）里各天的 HH:MM | 超过当月天数 → 按当月最后一天（2 月 31 号 = 2 月 28/29 号）；多选且短月收敛后同一天只推一次（30、31 号在 2 月只推 28 号一次） |
| `once` | `datetime` 那一刻 | 过去就永远不触发；定时推完自动 `enabled=false, finished=true` |
| `countdown` | 保存时一次性折算成 `once`：`now + hours 时 + minutes 分` | 只存在于前端提交那一刻，`resolveCountdown` 折完就把 type 改成 `once`、hours 清零；合计 <1 分钟兜底 1 分钟，小时上限 720（界面轮盘给到 0–72） |
| `interval` | 从 `base` 开始每 `minutes` 分钟 | `base` = schedule.start > created > now；**首次触发在 base 之后一个间隔**，故意不立刻推 |

### 5.3 一条推送的收件人解析顺序（`resolveTarget`）

1. 任务选的 `recipient_id` 对应设备；
2. 任务自己填的 `server`/`key`（缺哪个用全局兜底）；
3. 设备列表第一台；
4. 全局 `bark_server` + `default_key`。

界面上“发给谁”显示的名字也来自这里（`taskView.recipient_name`）。

### 5.4 请求 Bark 的两种姿势（`push.go`）

- 优先 `POST {server}/push`，JSON body：`device_key / title / body / level / group / sound / icon / volume`。
  - **`volume` 必须是数字**，不能是字符串；`volume <= 0` 时这个字段完全不出现（Bark 那边就是“跟随手机”）。
  - 客户端超时 `barkTimeout = 30s`：必须大于 bark-server 转发 APNs 的 20s 上限，才能在卡住时拿到服务端真实的 500 报错而不是客户端自己的超时。
- POST 失败（网络错误或返回非 200 / code≠200）时，回退到旧版 GET：`GET {server}/{key}/{urlencoded title}/{urlencoded body}?level=&sound=&volume=`。
- 不用 `url.QueryEscape` 之外的编码，中文标题已经处理过。

### 5.5 防重入与失败重试

`runTask` 先把 `last_run` + `last_result="推送中…"` 落盘再发请求，发完再写结果。所以慢请求期间不会在同一轮被重复触发。**别把顺序倒过来**，这是修过的 bug。

定时任务（`reason == "定时"`）第一次推送失败后，`barkPushRetry` 隔 3 秒（`barkRetryDelay`）自动再试一次，避免上游 APNs 偶发 500 让单次任务的一次抖动直接变成漏推；手动推送和测试接口仍只发一次，避免 UI 等太久。

---

## 6. 前端结构

`fpk/app/www/` 三个文件，没有构建步骤，改完刷新页面就是最新：

- `index.html`：两块（左：任务分组 + 推送记录；右：接收设备），两个弹窗（任务、设备）。
- `app.js`：全局 `state` 存 `/api/state` 的返回，任何写操作后服务端回整个 state，直接重渲染。**没有虚拟 DOM，全量 innerHTML**，简单但要求渲染函数别太慢（现在任务量级是几十条，随便）。
- `style.css`：`--brand`、`--bg`、`--line` 等变量在 `:root`，暗色模式在 `@media (prefers-color-scheme: dark)` 里覆盖同一批变量。**改配色先改变量，别硬编码十六进制。**

### 6.1 分组规则（`app.js:21` BUCKETS / `:140` bucketOf）

固定顺序，`hideEmpty: true` 的组为空时不占版面：

```
单次 → 每天 → 每周 → 每月 → 按间隔 → 已暂停 → 已终止 → 未排程
```

- 单次：置顶，组内按 `next_run` 升序（近的在上）。
- 每天：按 HH:MM 从早到晚。每周：先按最小星期几，再按时间。每月：先按最小日期（`domsOf(s)[0]`），再按时间。
- 已暂停 = `enabled:false` 且不是“单次推完”；已终止 = `isFinished()` 为真。
- 未排程 = 启用了但算不出下次（比如单次时间已过）。
- 折叠状态存在 `localStorage["barkpush.collapsed"]`。

### 6.2 DOM 约定

- 表单元素 `id` 以 `f` 开头（`fName`/`fTitle`/`fBody`/`fTime`/`fDom`/`fVolume`…），列表容器是 `taskGroups`/`recList`/`historyList`。
- 事件用委托：`#taskGroups` 上监听 `[data-act]`（toggle/run/edit/del），`#recList` 上监听设备操作。
- 新增表单字段的完整链路：`index.html` 加控件 → `openModal` 回填 → `collect()` 收集 → `web.go:87 applyMap` 登记 → `config.go normalize` 收敛。

### 6.3 两个交互细节（改之前先读代码，别想当然）

- **音量条**：选「紧急通知」时在下方展开（文档流内，不是绝对定位浮层——绝对定位会盖住下一个字段，看着像坏了）。点页面其它地方收起，收起用的是 `click` 而不是 `pointerdown`：用 pointerdown 会先收起、布局一变把那一下点击吃掉，用户点别的按钮就没反应（这是实际踩到的）。
- **通知类型四个按钮**：`grid-template-columns: repeat(4, minmax(0,1fr))`，文案短（时效性/重要警告/静默/紧急通知），因为四分之一宽度放不下原来的长描述。

### 6.4 手机上 / 飞牛 App 内嵌 webview

楠哥主要在 **飞牛 iOS App** 里用（WKWebView），那里有一套单独的约束，专门修过一轮：

- **布局**：`@media (max-width: 700px)` 里任务卡从横排改竖排——`.task-side`（开关 + 三个按钮）在窄屏占 174px，会把 `.task-main` 挤到 70px，文字出现「一」字一行。改完 `.task-main` 是 293px。
- **iOS 聚焦放大**：所有输入框在窄屏下字号必须 ≥ 16px，否则点一下输入框，Safari/WKWebView 会自动把整页放大，用户看到的就是"界面错位"。这条比任何布局调整都关键。
- **高度单位**：弹窗高度不认 `vh/dvh`，认 JS 写进 `--appvh` 的 `visualViewport.height`（`syncViewport()`），`--vvtop` 同步 `visualViewport.offsetTop`；`vh` 只当兜底。原因：App 内嵌 webview 的 `dvh` 不等于看得见的高度，键盘弹出时布局视口也不跟着变。
- **弹窗形态**：手机上 `align-items: flex-end` + 整宽 + 顶部圆角，从底部升起（`@keyframes sheet`），键盘弹出时底部按钮不会被顶出屏幕。
- **滚动归属**：弹窗打开时 `openModal()` / `openRecip()` 会 `lockScroll()`（body 变 `position: fixed` + 记 `pageYOffset`，关闭时还原）。不锁的话在 iOS 上滑到弹窗滚动尽头，手势会传给背后的页面，整页跟着弹，就是楠哥说的"上下左右都有滑条、滑起来特别难受"。
- **横向溢出**：`.modal-body` 是 `overflow-x: hidden`，`.field/.sched/.mini` 一律 `min-width: 0`，表单控件 `max-width: 100%`；`.weekdays` / `.row-2` / `.inline` 全放开换行。`html, body` 也加了 `overflow-x: hidden`——App 里宁可裁掉也不要出现左右滑条。
- **禁止放大**：`<meta name="viewport">` 带 `maximum-scale=1`，防止误触捏合把页面放大后一直左右滑。
- **日期/时间控件在 WebKit 上会忽略宽度**：`input[type=time|datetime-local]` 在 iOS 上带系统「下拉按钮」外观，`width:100%` 不生效，框比容器宽十几像素、右圆角被裁。修法是文件末尾 `@supports (-webkit-touch-callout: none)` 里改成 `appearance:none` + 左对齐 + 收回右侧留白；桌面 Chrome 保留原生外观和那颗时钟按钮。改这里记得两种引擎都看一眼。
- **新建任务的默认周期是「倒计时」**（`schedType` 初值、`setSched(s.type || "countdown")`、`#segType` 里倒计时的按钮带 `class="on"`），三处要一起改，否则新建和编辑会不一致（v2.5.5 之前默认是单次）。`#segType` 现在是 6 个按钮，手机段 `min-width: 48px` 才在 360 宽放得下。
- **手机端"点了立刻动"的三条约定（v2.5.6）**：手机上等一次 HTTP 往返（WiFi 上 30–100ms）再刷新界面，
  体感就是"慢半拍"。现在的做法是：
  0. **不只任务、设备**：清空记录、保存设备也是同一个套路（清空是"先清列表、再请求"，设备是"先收面板、再请求"），
     新加任何写操作都按这个模式来，别再"等响应再重绘"。
  0.5 **"关弹窗"不等于"卡片出现"**：2.5.6 只做到保存后立刻 `closeModal()`，卡片仍要等 POST 回来才 `renderTasks()`，
     用户照样觉得"点了半天没东西"。2.5.8 补齐：新建时 `shadowTask(payload)` 造一张 `pending` 占位卡先塞进
     `state.tasks`，编辑时就地改本地对象，都是**同一帧** `renderTasks()`；响应回来 `mergeState(d.state)` 换真卡，
     失败撤占位卡 + `openModal(payload)` 回填。
     - 占位卡必须是 `pending: true` 且**渲染时不带任何 `[data-act]` 按钮**：这时的 id 服务端还不存在，
       点删除会打到 `/api/delete/tmp*`。
     - 占位卡要自己折算周期（`shadowSchedule()` 把 `countdown` 换成 `once + datetime`），否则卡片上显示"单次"两个字。
     - `pendingOps > 0` 时跳过一分钟自动刷新，否则定时器会把占位卡冲掉。
     - 一次性替换整个 `state` 都会踩"带回来"的坑，统一走 `mergeState(next)`：保留本地占位卡、剔除 `removedIds` 里的。
  1. **保存类**：`collect()` 校验通过后立刻 `closeModal()`，请求在后台发；成功再 `toast` + 重绘，
     失败用 `openModal(payload)` 原样回填（新建失败时回填对象**不要带 id**，否则会走"编辑一条不存在的任务"路径）。
  2. **删除类**：两步确认 `armDelButton()`（变红「确认删除」，3 秒自动还原，全局只允许一个按钮处于该态），
     第二下先 `state.tasks.splice` 再从后台删；失败把 `removed` splice 回原位。
     **不要用 `confirm()`**：Android WebView 要弹系统对话框（慢一拍），iOS WKWebView 没实现
     `runJavaScriptConfirmPanel` 时直接返回 false，删除永远不执行；同样适用于设备删除。
  3. **开关类**：先翻 `t.enabled` 再 `renderTasks()`，失败翻回来。
  实现乐观更新时注意两点：**成功后不要整体 `state = d.state`**（会把同一时间被乐观删掉的另一条带回来），
  只重绘受影响的区域；`renderTasks()` 是全量重建（30 张卡约 6–8ms），比手改单张卡片省心，且 htmlCache 会
  跳过真正没变化的情况。`api()` 统一 15 秒超时，超时走失败分支回滚。
- **触摸反馈**：`.btn:active` / `.seg button:active` 等给 `transform: scale(.965)`，并给可点元素加
  `touch-action: manipulation`。手机上 `:hover` 不生效，没有 `:active` 就等于"按下去毫无反应"。
- **时间轮盘（`.pick` / `.wheel-col` / `.wheel`）**：每天、每周、每月、倒计时、按间隔五处共用 `makePick()`
  （`app.js`），每列高度固定 180 = 5 行 × 36，`wheel-pad` 上下各 72 让首尾也能居中，
  `scroll-snap-type: y mandatory` 保证停下时一行正好在中间，选中值 = `round(scrollTop / 36)`。三条必须记住的坑：
  1. 面板还是 `display:none` 时给 `scrollTop` 赋值会被夹成 0（那一刻 `scrollHeight` 还是 0），
     所以 `restore()` 只在面板可见后调用：`setSched()` 的五处显隐**全部切换完**再 `refreshPicks()`，
     `openModal()` 里等 `mask.show` 之后再来一次。顺序写反，界面就会显示 0/00 而状态里其实是 9:00。
  2. 切走面板时浏览器会把 `scrollTop` 清 0 并触发一次 `scroll`，`read()` 里必须 `if (!wheel.offsetParent) return`，
     否则切一次面板就把用户选的值写成 0。
  3. 选中行的底色只能用 `.pick::before`：`::after` 的绘制层级在子元素之上，会把中间那两行数字整块盖掉。
- 轮盘的单位小字（时/分、小时/分钟）是绝对定位在 `.wheel-col` 底部的，`.pick` 的 `margin-bottom` 就是给它留的位置，调高度记得一起改。
- **每月多选日期**：前端不再用 `<select id="fDom">`，改成 `#domBox` 里 31 个 `button[data-dom]`（7 列网格）。
  提交 `schedule.doms = [排序后的日期]` 并同步 `schedule.dom = doms[0]`。后端 `monthlyDays()` 兼容老数据：
  `len(DOMs)==0` 时回退到 `[DOM]`。`monthlyTimesIn()` 会把 29–31 号按 `domOf` 收敛后**去重**
  （30、31 号在 2 月都收敛到 28 号，不去重会算出两个相同时刻）；`monthlyOccurrence` 在同月候选里找
  第一个 `> now`（forward）或最后一个 `<= now`（backward），所以多选 1、15 号时 12-10 的下一次是 12-15、
  12-15 10:00 的下一次是 1 月 1 号。
- **空分组默认折叠**：`isClosedGroup(key, count)` 合成两件事——用户手动收起的（`barkpush.collapsed`）与
  「没有任务且用户没手动点开过」的（`AUTO_COLLAPSE_EMPTY` + `barkpush.expandedEmpty`）。
  点标题时**先切 class 再存状态**（不等渲染），空组被点开要记进 `expandedEmpty`，否则下次 `renderTasks()` 又按默认折叠弹回去。
- **遮罩**：`backdrop-filter: blur()` 在 WKWebView 上很贵，已从 `.mask` 移除，只在 `hover: hover` 的设备上保留；手机上整屏大阴影也换成了 `0 -1px 24px`。
- **触摸态**：`@media (hover: none)` 里把 `.group-head:hover` / `.btn.ghost:hover` 的底色还原，否则 iOS 上点过的元素会一直保持 hover 底色，看起来像卡住。
- **遮罩**：`backdrop-filter: blur()` 在 WKWebView 上很贵，已从 `.mask` 移除，只在 `hover: hover` 的设备上保留。

### 6.5 性能：渲染缓存

`app.js` 里 `setHTML(id, html)` 会把上次的 HTML 字符串记住，内容没变就跳过 `innerHTML` 赋值。原因是页面每 60 秒自动拉一次 `/api/state` 并全量重渲染，任务多的时候每次都在滚动中重排整个列表，表现为"一顿一顿"。

**加新渲染点时请走 `setHTML`**，不要直接 `box.innerHTML = ...`；直接改 DOM class 的地方（比如分组折叠）记得把 `htmlCache[key]` 置空。

附带一个坑：如果某段交互是直接改按钮文案（例如「立即推送」→「推送中」），渲染被缓存跳过时按钮就不会自动还原，必须在请求回调里手动改回去（`run` 和 `devices/test` 两处已经这么处理）。

### 6.6 截图

`docs/screenshot-main.png` / `-task.png` / `-monthly.png` 是 README 用的，改界面要重截。用 Playwright + 本机 chromium（`/usr/local/bin/chromium`），先造演示数据（多设备 + 各种周期 + 一个已终止），再按 1240–1280 宽、`device_scale_factor=2` 截图。

---

## 7. 打包与发版

### 7.1 fpk 的规矩（照抄，别自创）

- `manifest` 是 `key = value`，**不是 TOML/JSON**；`version` 由 build.sh 用 sed 读，改版本只改这一行。
- `platform = x86`，只塞 `app/server/barkpush-linux-amd64` 一个二进制，`cmd/main` 直接启动它（不再按 `uname -m` 挑；ARM64 版以后再说）。
- 桌面入口靠 `desktop_uidir = ui` + `desktop_applaunchname = barkpush.Application`，对应 `app/ui/config`（里面写 `port=${wizard_port}`）。
- 端口走安装向导：`wizard/install` 收 `wizard_port`，`cmd/config_callback` 写进 `etc/settings.conf`，`cmd/main` 优先读它，其次 `TRIM_SERVICE_PORT`，最后 8317。
- 生命周期脚本返回码有语义：`status` 要 **exit 0（运行中）/ exit 3（没运行）**，`start`/`stop` 成功 exit 0。搞错飞牛会认为应用挂了。
- 飞牛调脚本时 PATH 极简，`cmd/main` 第一行就 `export PATH=...`，脚本里一律用绝对路径。

### 7.2 打一个包

```bash
./scripts/build.sh          # 未签名，本地/CI 通用
./scripts/build.sh --sign   # 需要先 fnpack cert import 过开发者证书
```

脚本会：清残留（含旧的双架构 arm64）→ 编译 `linux/amd64`（`-trimpath -ldflags "-s -w -X main.buildVersion=<manifest 里的 version>"`）→ 校验 `privilege/resource/config/wizard` 是不是合法 JSON → `bash -n` 所有生命周期脚本 → `fnpack build` → 产物 `dist/barkpush-<ver>-x86.fpk`。

### 7.3 装完自检（每次发版都做）

```bash
mkdir -p /tmp/x/var /tmp/x/etc
tar xzf dist/barkpush-<ver>-x86.fpk -C /tmp/x
tar xzf /tmp/x/app.tgz -C /tmp/x
TRIM_APPDEST=/tmp/x TRIM_PKGVAR=/tmp/x/var TRIM_PKGETC=/tmp/x/etc TRIM_SERVICE_PORT=8501 \
  bash /tmp/x/cmd/main start ; echo "start=$?"
curl -s localhost:8501/api/ping            # 期望 {"ok":true,"version":"<ver>"}
TRIM_APPDEST=/tmp/x TRIM_PKGVAR=/tmp/x/var TRIM_PKGETC=/tmp/x/etc \
  bash /tmp/x/cmd/main status ; echo "status=$?"   # 期望 0
TRIM_APPDEST=/tmp/x TRIM_PKGVAR=/tmp/x/var TRIM_PKGETC=/tmp/x/etc \
  bash /tmp/x/cmd/main stop ; echo "stop=$?"
```

### 7.4 发版（只有楠哥说“推送”才做）

三处版本号要一起动，漏一处就会出现“界面显示 2.4.0、包是 2.5.0”：

1. `fpk/manifest`：`version` + `changelog`（一行中文）
2. `src/main.go`：`buildVersion`（仅本地 `go run` 时兜底，打包时会被 ldflags 覆盖）
3. `CHANGELOG.md` 加一段；`README.md` 的「升级说明」加一行

然后：

```bash
git add -A
git -c user.name=barkpush -c user.email=barkpush@local commit -m "vX.Y.Z <一句话>"
git -c user.name=barkpush -c user.email=barkpush@local \
  push "https://x-access-token:<PAT>@github.com/cczhao12/fnos-barkpush.git" HEAD:main
git tag -f -a vX.Y.Z -m "vX.Y.Z"
git -c user.name=barkpush -c user.email=barkpush@local \
  push -f "https://x-access-token:<PAT>@github.com/cczhao12/fnos-barkpush.git" refs/tags/vX.Y.Z
```

- **PAT 只能临时拼进 URL**，禁止写进 `.git/config`、禁止提交到仓库。用完提醒楠哥吊销。
- 推完会触发两个 Actions（main 一次、tag 一次），都 success 才算成功；tag 那次会走 `softprops/action-gh-release` 出 Release 附件。
- 校验：`GET /repos/cczhao12/fnos-barkpush/releases/tags/vX.Y.Z` 看 assets 大小，再把附件下载回来解包跑一遍 §7.3。
- 最后把 fpk 放到项目根目录，用 `present_files` 交给楠哥（他手机/电脑上直接能点）。

### 7.5 CI 做了什么（`.github/workflows/build.yml`）

`go vet` → `go test` → `go build` → `node --check fpk/app/www/app.js` → 校验包内 JSON → `build.sh` → 上传 artifact → 打 tag 时发 Release。Go 版本固定在 1.23，别用 1.22 以下的新语法，CI 会挂。

---

## 8. 踩过的坑（症状 → 原因 → 正确做法）

| 症状 | 原因 | 做法 |
| --- | --- | --- |
| 界面某字段改了没生效 | 后端 `applyMap` 没登记这个 key | 新字段一定在 `web.go:87` 加 case |
| JSON 里出现 `"weekdays": null` | `append([]T(nil), empty...)` 返回 nil | 用 `make` + `copy`，`clone()` 里已经这么写了 |
| 刚建好的任务立刻推了一条 | 没有“创建时间晚于触发时刻就跳过”的判断 | `tick` 里那道闸，别删 |
| NAS 关机两天后开机，收到一串补推 | 没有宽限窗口 | `graceWindow = 6h`，超过就标记跳过 |
| 一条消息被推两次 | 先发请求后写 last_run，慢请求期间被下一轮重复触发 | 先落「推送中…」占位再发 |
| 生命周期脚本报“找不到命令” | 飞牛给的 PATH 极简 | 脚本里显式 export PATH + 绝对路径 |
| `status` 永远显示运行中 | 返回码写错 | 运行中 exit 0，未运行 exit 3 |
| 本地测试 `pkill -f barkpush` 把自己那个 bash 也杀了 | `-f` 匹配整条命令行 | 用 pid 文件，或 `pkill -x barkpush`（注意 `comm` 只取前 15 字符，打包后的二进制 comm 是 `barkpush-linux-`） |
| `/tmp` 里的脚本、演示数据过一会儿没了 | 环境会周期性清 `/tmp` | 需要留的东西放仓库或 `$HOME` 下 |
| 时间输入框右边的小图标点不着 | 原生 `::-webkit-calendar-picker-indicator` 默认又小又淡 | `style.css` 里给它 40×28 的底 + 自绘 SVG 图标，并给输入框留 `padding-right: 50px` |
| 点别处收浮层，结果那一下点击没生效 | `pointerdown` 收起导致布局变化，click 目标被换掉 | 换成 `click` 里收起 |
| 手机上任务卡文字一字一行 | 窄屏仍是横排，按钮区占掉 174px | `max-width:700px` 下 `.task` 改 `column`，动作行落到底部 |
| 点输入框后整页变大、看起来错位 | iOS 对 <16px 的输入框会自动缩放 | 窄屏表单统一 `font-size:16px` |
| 手机上滚动一顿一顿 | 遮罩 blur + 每 60 秒全量重建列表 | 去掉 blur；`setHTML` 缓存相同 HTML |

---

## 9. 改完必过的验收单

任何一次改动，交付前跑完这七步（这几步已经重复了五轮，别省）：

```bash
cd src && gofmt -l . && go vet ./... && go test ./... && cd ..
node --check fpk/app/www/app.js
./scripts/build.sh
# §7.3 的解包冒烟
# 界面看一眼：浅色 + 深色各一张截图（改过界面时更新 docs/）
# 版本号三处同步（发版时）
# CHANGELOG / README（发版时）
```

改调度逻辑（`schedule.go`）**必须**在 `schedule_test.go` 补用例，尤其是跨月、短月、闰年、跨年这几种。

---

## 10. 扩展指南：加一种新周期

> 先想想是不是真需要新 `type`：如果它只是「换个方式填一个绝对时间」，照 `countdown` 的做法——前端提交一个伪 type，后端在保存路径里折算成 `once` 并清掉辅助字段，调度器完全不用动，单测也只测折算函数。

按这个顺序改，六处一个都不能漏（以“每年”为例）：

1. `config.go`：`Schedule` 加字段（比如 `Month int`）；`normalize` 的 `switch s.Type` 加上新类型并收敛非法值。
2. `schedule.go`：`prevOccurrence` 和 `nextOccurrence` 各加一个 `case`；抽一个 `xxxOccurrence(s, now, forward)` 复用两份逻辑（`monthlyOccurrence` 就是模板）。
3. `schedule_test.go`：补 next/prev 用例 + 一个边界用例。
4. `index.html`：`#segType` 加按钮、加 `#schedXxx` 面板（参考 `#schedMonthly` 的 `.row-2` + `.mini` 结构）。
5. `app.js`：`BUCKETS` 加组、`bucketOf` 加分支、`scheduleText` 加文案、`setSched` 加显隐、`collect` 收集字段。
6. 打包 → 截图 → CHANGELOG。

---

## 11. 版本历史

| 版本 | 要点 |
| --- | --- |
| v2.5.4 | 「推送时间」加倒计时（x 小时 y 分钟后推一次），服务端折成单次；手机段 6 个周期按钮收窄到一屏 |
| v2.5.5 | 默认周期改倒计时；五处时间选择统一成时/分轮盘（点选 + 滚轮 + 滑动手感） |
| v2.5.6 | 手机端交互立即响应：保存即关弹窗、删除两步确认、开关即时翻面、按压态、15s 超时回滚 |
| v2.5.7 | 清空记录/设备保存也即时生效；记录列表离屏条目跳过渲染 |
| v2.5.8 | 新建/编辑任务与设备点下即入列（占位卡）；空分组默认折叠；推送超时不再静默 |
| v2.5.9 | 每月任务支持多选日期（1–31 按钮网格）；`schedule.doms` 多日调度，老 `dom` 字段兜底 |
| v2.5.10 | 客户端超时 12s→30s（高于 bark-server 的 20s APNs 上限）；定时推送失败后等 3s 自动重试一次，手动/测试不重试 |
| v2.5.11 | 只编译 x86_64（amd64），`platform = x86`，去掉 ARM64 二进制；包名 `barkpush-<ver>-x86.fpk`，包体约 2.6 MB |
| v1.0.x | 单文件 Python 版（`http.server` + 调度线程），包 76 KB |
| v2.0.0 | 重写成 Go（用户要求），五文件结构，包 4.9 MB；修掉空数组 null、推送竞态 |
| v2.1.0 | 多接收设备（`recipients` 列表 + 每设备测试 + 被引用时禁止删除 + 旧配置自动迁移） |
| v2.2.0 | 按任务周期分组 |
| v2.3.0 | 单次任务合并置顶 |
| v2.4.0 | 紧急通知可调音量（`volume` 1–10，仅 critical） |
| v2.5.0 | 每月周期、已终止分组、单次改名置顶、通知类型横排缩小、必填星号、拾取按钮加宽、红色图标、音量改为弹出滑杆、任务名自动命名 |

每次发版的资产都在 GitHub Releases：v2.5.11 起 x86-only 约 2.6 MB，之前的双架构包 4.9–5.2 MB 属于正常。

---

## 12. 已知待办 / 楠哥还没拍板的

- **单次任务卡片重复**：卡片上同时有「单次 12-28 09:00」和「下次 12-28 09:00」，读起来啰嗦。我提过要去掉单次卡片的“下次”，他没表态。
- **已终止能否重新排期**：现在「已终止」只能看和删。他说过“想给单次任务改个新时间重来”可以加，但还没确认。
- **端口占用提示**：只在 `cmd/main` 启动失败时写进临时日志文件，界面上看不到。可以考虑在安装向导里加个探活。
- **通知图标自定义**：`icon` 字段后端存了但界面没入口（Bark 支持 `icon` URL）。
- 界面的「高级选项」里“单独指定服务器地址/Key”其实很少用，因为已经有设备列表；保留是为了兼容老任务。

---

## 13. 红线（别做的事）

1. 不引入 npm / 打包器 / 前端框架。NAS 上没有 Node，构建链越短越好。
2. 不加 Go 第三方依赖。现在是纯标准库，`go.sum` 都没有，这是刻意的（离线也能编）。
3. 不改成 Docker 分发（他明确否过），也不回到 Python / Node / PHP。
4. 不改数据文件路径与权限（`var/config.json`，0600）；卸载重装不能丢配置，靠的就是它落在 `TRIM_PKGVAR`。
5. 不把 PAT 写进仓库或 `.git/config`。
6. 不在没被明确要求时 commit / 打 tag / 发 Release（见 §1.1）。
7. 不改 `manifest` 的 `appname = barkpush`——改了等于换一个应用，老用户的 `var` 目录会被丢下。
