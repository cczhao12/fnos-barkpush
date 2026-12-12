# Bark 定时推送 · 飞牛 fnOS 应用

[![Build FPK](https://github.com/cczhao12/fnos-barkpush/actions/workflows/build.yml/badge.svg)](https://github.com/cczhao12/fnos-barkpush/actions/workflows/build.yml)
[![Release](https://img.shields.io/github/v/release/cczhao12/fnos-barkpush?color=blue)](https://github.com/cczhao12/fnos-barkpush/releases)
[![License](https://img.shields.io/github/license/cczhao12/fnos-barkpush)](LICENSE)

把「定时推送」这件事做进飞牛 NAS：打开一个网页界面，把家里几台手机的 Bark 地址和 Key 存成「接收设备」，设好时间、内容和通知类型，到点它就会推给任务里选中的那台手机。

后端是一个 Go 写的单文件静态二进制（标准库 only，不依赖 Docker、不依赖 Python、不依赖任何第三方服务），前端是三个原生文件，装完即用。

![主界面](docs/screenshot-main.png)

手机 / 飞牛 App 内嵌打开时自动切单列，按钮放大到能点准：

![手机界面](docs/screenshot-mobile.png)

## 功能

- **图形化界面**：桌面图标点开即用，无需敲命令、改配置文件
- **手机上也能操作**：窄屏自动改单列、按钮与开关加大、表单字号 16px 避免 iOS 聚焦放大；弹窗在手机上是从底部升起的整宽面板，键盘弹出不会把「保存」顶走
- **零依赖运行**：Go 静态编译，NAS 上不用装解释器；包里同时含 x86_64 与 ARM64 两个二进制，`platform = all`
- **端口可选**：装的时候填端口（默认 8317），端口被占用时不用改文件
- **多台接收设备**：每台手机的地址和 Key 存一次，起个名字（我的 iPhone / 老爸的手机 / 公司 iPad），建任务时直接选发给谁；改 Key 只改设备那一条，相关任务全部跟着生效
- **按任务周期分组**：**单次**排在最上面（按发生时间由近到远），其后是 **每天** / **每周** / **每月** / **按间隔**，都是可折叠的栏目；关掉的任务分成 **已暂停**（手动关）和 **已终止**（单次推完自动收摊）
- **Bark 服务器可配**：官方 `https://api.day.app` 或自建服务都行，每台设备可以指向不同的服务器
- **多种推送时间**
  - 每天某个时刻（如 23:00）
  - 每周某几天（如周三、周五 18:30）
  - 每月某一天（如每月 1 号 10:00；选 29–31 号时短月按月末算）
  - 倒计时（x 小时 y 分钟后推一次，保存后开始计时）
  - 单次（指定年月日时分）
  - 按固定间隔（如每 120 分钟）
- **四种通知类型**：时效性通知 / 重要警告 / 静默通知 / 紧急通知，对应 Bark 的 `level`
- **紧急通知可调音量**：点「紧急通知」时弹出音量条，给 1–10 档，点别处收起；0 表示跟随手机音量键
- **内容支持占位符**：`{{date}}` `{{time}}` `{{datetime}}` `{{weekday}}` `{{host}}`
- **立即推送**：不用等到点，手动触发一次验证效果
- **推送记录**：最近 120 条结果，成功失败一目了然
- **数据不丢**：配置和记录存在应用数据目录，卸载重装仍在
- **低占用**：常驻内存约 6 MB，空闲时 CPU 占用基本为 0

##### 建任务时选「发给谁」

![新建任务](docs/screenshot-task.png)

##### 把设备存成列表，随用随选

![接收设备](docs/screenshot-devices.png)

## 安装

### 方式一：下载现成的 fpk（推荐）

1. 到 [Releases](https://github.com/cczhao12/fnos-barkpush/releases) 下载最新 `barkpush-<版本>-all.fpk`（x86 / ARM 通用）
2. 飞牛桌面 → **应用中心** → 左下角 **手动安装** → 上传该文件
3. 安装向导里可以改服务端口（默认 8317），接着填 Bark 服务器地址和默认 Key
4. 装完桌面会出现「Bark 定时推送」图标

> 包是小范围自用打包，未做官方签名，安装时若提示来源未知，确认后继续即可。

### 方式二：自己编译

见下方「开发与构建」。

## 使用

1. 在右侧 **接收设备** 里点「添加」，给每台要收消息的手机存一条
   - 名字随便起，任务里就显示这个名字
   - 服务器：官方填 `https://api.day.app`，自建填 `http://192.168.1.10:8080`
   - Key 在 iPhone 的 Bark App 首页，地址最后一段就是
2. 每台设备点一下 **测试**，对应手机收到消息说明通了
3. 点 **新建任务**，在「发给谁」里选中设备，填名称、通知类型、标题、内容、时间，保存
4. 到点自动推送；也可以在任务卡上点 **立即推送** 手动触发

任务列表按任务周期自动分组：**单次**排最上面，组内按发生时间由近到远（2026-12-28 → 2027-06-01 → 2028-03-01 这样往后排）；后面依次是 **每天**、**每周**、**每月**、**按间隔**。点栏目标题可以折叠，折叠状态会记住。关掉的任务分成两组：**已暂停**是手动关的，重新打开开关就继续；**已终止**是单次任务推完自动停下的，留着做记录。没有可用时间的任务进 **未排程**。

### 关于四种通知类型

| 类型 | Bark level | 表现 |
| --- | --- | --- |
| 时效性通知 | `active` | 立即亮屏弹出，需要系统设置里允许「时效性通知」 |
| 重要警告 | `timeSensitive` | 可以穿透专注模式 |
| 静默通知 | `passive` | 不亮屏不响铃，只安静地进通知中心 |
| 紧急通知 | `critical` | 响铃且无视静音开关，需要在 Bark App 内开启「关键警报」权限 |

**关于音量**：iOS 普通推送（前三种）不允许 App 指定音量，只能靠手机侧边音量键；只有「紧急通知」能在 Apple 提供的接口里带音量（0.0–1.0，Bark 映射成 1–10 档），前提是 Bark 已经拿到「关键警报」权限。所以只有选了「紧急通知」时弹出的音量条才有意义，其余级别 Bark 会忽略这个参数。

### 关于端口

- 端口在安装向导里设置，默认 `8317`，范围 1024–65535
- 安装时写进 `etc/settings.conf`，启动脚本和程序都读它，优先级：`settings.conf` > 系统注入的 `service_port` > 8317
- 桌面图标的地址也跟着向导里填的端口走；装好后想换端口，卸载重装最快
- 需要飞牛 fnOS `1.2.1200` 及以上（用到向导变量作为服务端口）

### 关于时间

- 时间按 NAS 系统时区计算，国内一般就是 `Asia/Shanghai`
- 应用每 15 秒检查一次任务，误差在 15 秒以内
- 如果 NAS 在计划时间处于关机状态，开机后 6 小时内会补推一次，超过就跳过并标记「错过推送时间」
- 间隔任务从建好那一刻起算，第一次推送在一个间隔之后

### 升级说明

- 2.5.3 → 2.5.4：新增「倒计时」周期（x 小时 y 分钟后推一次），老任务不受影响
- 2.5.2 → 2.5.3：默认周期改为「单次」，时间框在 iOS 上不再被截断；老任务不受影响
- 2.5.1 → 2.5.2：只改手机端弹窗的滚动与尺寸，任务、设备、记录都不受影响
- 2.5 → 2.5.1：只动界面与交互，任务、设备、记录都不受影响
- 2.4 → 2.5：新增每月周期与「已终止」分组，原有任务自动归类，不用重设
- 2.3 → 2.4：新增提示音量设置，老任务不受影响（音量为空＝跟随手机）
- 2.2 → 2.3：一次性任务合并成一栏并排到最上面，装完直接生效
- 2.1 → 2.2：只改了列表分组方式，装完直接生效，数据和配置都不动
- 2.0 → 2.1：覆盖安装即可，原有的全局地址和 Key 会自动变成第一台设备「我的 iPhone」，老任务的收件人指向它，行为不变
- 1.x → 2.x：`config.json` 字段向后兼容，任务和历史记录都在，日志格式、接口路径保持一致

## 开发与构建

### 环境

- Go 1.20+（只用标准库，无第三方依赖）
- 飞牛官方打包工具 [fnpack](https://developer.fnnas.com/docs/cli/fnpack/)，脚本会自动下载到 `.tools/`

### 本地跑起来

```bash
./scripts/dev.sh          # 默认 http://127.0.0.1:8317
PORT=9000 ./scripts/dev.sh
```

数据写在 `.devdata/`，方便随时删掉重来。

### 打包 fpk

```bash
./scripts/build.sh              # 交叉编译 amd64 + arm64，生成 dist/barkpush-<版本>-all.fpk（未签名）
./scripts/build.sh --sign       # 用已导入的开发者证书签名
```

签名需要先 `fnpack cert import -key developer.key -crt developer.crt`，证书申请见官方文档「应用签名」。**本地调试用 `--nosign` 就够了**，只有上架应用中心才必须签名。

### GitHub Actions 云编译

`.github/workflows/build.yml` 已经配好：

- 推送到 `main` / 发 PR：`setup-go` → `go vet` → 交叉编译 → 打包，产物在 Actions 的 Artifacts 里
- 打 `v*` 标签：自动创建 Release 并附上 fpk

```bash
git tag v2.0.0
git push origin v2.0.0
```

## 项目结构

```
.
├── .github/workflows/build.yml   # 云编译
├── src/                          # Go 后端（单个 main 包，按职责分文件）
│   ├── main.go                   # 启动、端口解析、调度循环、优雅退出
│   ├── config.go                 # 配置读写、任务模型、并发保护
│   ├── schedule.go               # 每天 / 每周 / 每月 / 单次 / 间隔 的时间计算（倒计时在保存时折算成单次）
│   ├── push.go                   # Bark 请求（POST /push + 旧版 GET 回退）
│   └── web.go                    # HTTP 路由与静态文件
├── fpk/                          # 飞牛应用包目录（fnpack 打包的输入）
│   ├── manifest                  # 应用身份：名称、版本、端口、桌面入口
│   ├── ICON.PNG / ICON_256.PNG   # 64 / 256 图标
│   ├── cmd/                      # 生命周期脚本 main / install_* / uninstall_* ...
│   ├── config/
│   │   ├── privilege             # 以 package 用户身份运行
│   │   └── resource              # 不额外声明共享目录
│   ├── wizard/install            # 安装向导：服务器地址、默认 Key、端口
│   └── app/                      # 安装后映射到 target/
│       ├── server/               # 打包时放入 barkpush-linux-amd64 / arm64
│       ├── www/                  # 前端：index.html / style.css / app.js
│       └── ui/config             # 桌面入口定义
├── scripts/build.sh              # 交叉编译 + 打包
├── scripts/dev.sh                # 本地开发启动
└── docs/                         # 截图
```

### 后端接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/state` | 任务、设置、记录、下次触发时间 |
| POST | `/api/settings` | 保存服务器地址与默认 Key |
| POST | `/api/recipients` | 新增接收设备 |
| POST | `/api/recipients/<id>` | 修改接收设备（改名字 / 地址 / Key） |
| DELETE | `/api/recipients/<id>` | 删除接收设备（有任务在用时会拦下） |
| POST | `/api/recipients/<id>/test` | 给指定设备发测试消息 |
| POST | `/api/tasks` | 新建任务 |
| POST | `/api/tasks/<id>` | 修改任务（含启停） |
| DELETE | `/api/tasks/<id>` | 删除任务（与 `/api/delete/<id>` 等价） |
| POST | `/api/run/<id>` | 立即推送一次 |
| POST | `/api/delete/<id>` | 删除任务 |
| GET | `/api/ping` | 健康检查，返回版本号 |
| POST | `/api/test` | 发送测试消息 |
| POST | `/api/history/clear` | 清空记录 |

## 已知限制

- 服务监听在 `0.0.0.0:<端口>`，同一局域网内可直连访问，请勿把该端口暴露到公网
- 端口只在安装时确定，运行中改端口需要重新安装
- 通知类型里「紧急通知」需要 iPhone 端在 Bark App 内单独授权关键警报
- 应用没有做多用户权限，建议只在个人 NAS 使用
- 设备 Key 以明文存在 `config.json`（权限 600，只有运行用户可读），别把 NAS 账号借给别人
- 一个包同时装了两套二进制，体积约 5 MB（1.x 的 Python 版只有 76 KB）

## License

MIT
