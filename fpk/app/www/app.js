/* Bark 定时推送 · 界面逻辑 */
(function () {
  "use strict";

  var state = { version: "", now: "", recipients: [], tasks: [], history: [] };
  var editingId = null;
  var editingRecipId = null;
  var schedType = "countdown";
  var collapsed = loadCollapsed();

  /* ---- 视口高度 + 滚动锁 ----
     飞牛 App 内嵌 WKWebView 里 100vh / 100dvh 不一定等于真正看得见的高度，
     键盘弹出时布局视口也不跟着变。这里把 visualViewport 的真实高度写成 --appvh，
     弹窗高度只认这个值；同时弹窗打开时把 body 固定住，滑动不会被背后的页面抢走。 */
  var lockedY = 0;
  var vvPending = false;

  function syncViewport() {
    var vv = window.visualViewport;
    var h = Math.round(vv ? vv.height : window.innerHeight);
    var top = Math.round(vv ? vv.offsetTop : 0);
    var root = document.documentElement;
    root.style.setProperty("--appvh", h + "px");
    root.style.setProperty("--vvtop", top + "px");
  }

  function syncViewportSoon() {
    if (vvPending) return;
    vvPending = true;
    requestAnimationFrame(function () { vvPending = false; syncViewport(); });
  }

  function lockScroll() {
    if (document.body.classList.contains("is-locked")) return;
    /* 桌面宽度下锁页面会因为没有滚动条而让内容横向抖一下，只在手机宽度锁 */
    if (window.innerWidth > 700) return;
    lockedY = window.pageYOffset || document.documentElement.scrollTop || 0;
    document.body.style.top = -lockedY + "px";
    document.body.classList.add("is-locked");
  }

  function unlockScroll() {
    if (!document.body.classList.contains("is-locked")) return;
    document.body.classList.remove("is-locked");
    document.body.style.top = "";
    window.scrollTo(0, lockedY);
  }

  function modalBody() { return $("mask").querySelector(".modal-body"); }

  var LEVELS = {
    active: "时效性通知",
    timeSensitive: "重要警告",
    passive: "静默通知",
    critical: "紧急通知"
  };
  var WEEK = ["一", "二", "三", "四", "五", "六", "日"];

  // 按「任务周期」分组：单次的排最上面（按发生时间由近到远），依次是每天 / 每周 / 每月 / 按间隔；
  // 关掉的任务分成「已暂停」（手动关）和「已终止」（单次推完自动收摊）两栏
  var BUCKETS = [
    { key: "once", title: "单次", hint: "按发生时间从近到远", sort: "next", hideEmpty: true },
    { key: "daily", title: "每天", hint: "固定时刻，每天都发", sort: "time" },
    { key: "weekly", title: "每周", hint: "按选中的星期几发", sort: "week" },
    { key: "monthly", title: "每月", hint: "每月固定几号发", sort: "dom" },
    { key: "interval", title: "按间隔", hint: "每隔一段时间发一次", sort: "next" },
    { key: "paused", title: "已暂停", hint: "手动关掉的，启用后继续", sort: "next", hideEmpty: true },
    { key: "terminated", title: "已终止", hint: "单次任务已经推完", sort: "last", hideEmpty: true },
    { key: "unscheduled", title: "未排程", hint: "时间已过或还没设好", sort: "next", hideEmpty: true }
  ];

  function $(id) { return document.getElementById(id); }

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;")
      .replace(/"/g, "&quot;")
      .replace(/'/g, "&#39;");
  }

  // 15 秒没回音就当失败：NAS 卡住时按钮不会一直"保存中"，乐观更新也能回滚
  function api(path, method, body) {
    var opt = { method: method || "GET", headers: {} };
    if (body !== undefined) {
      opt.headers["Content-Type"] = "application/json";
      opt.body = JSON.stringify(body);
    }
    var ctrl = typeof AbortController === "function" ? new AbortController() : null;
    var timer = null;
    if (ctrl) {
      opt.signal = ctrl.signal;
      timer = setTimeout(function () { ctrl.abort(); }, 15000);
    }
    return fetch(path, opt).then(function (r) {
      clearTimeout(timer);
      return r.json().catch(function () { return {}; }).then(function (d) {
        if (!r.ok && d && !d.error) d.error = "HTTP " + r.status;
        return d;
      });
    }).catch(function (e) {
      clearTimeout(timer);
      if (e && e.name === "AbortError") throw new Error("请求超时（15 秒）");
      throw e;
    });
  }

  // 渲染缓存：内容没变就跳过 innerHTML 赋值。每分钟的自动刷新因此不会重排整个列表，
  // 滚动中不会抖，老手机上的“一顿一顿”主要来自这里。
  var htmlCache = {};
  function setHTML(id, html) {
    if (htmlCache[id] === html) return;
    htmlCache[id] = html;
    var el = $(id);
    if (el) el.innerHTML = html;
  }

  var toastTimer = null;
  function toast(msg, isErr) {
    var el = $("toast");
    el.textContent = msg;
    el.className = "toast show" + (isErr ? " err" : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.className = "toast"; }, 2600);
  }

  /* ---------------- 时间处理 ---------------- */
  function parseLocal(s) {
    if (!s) return null;
    var d = new Date(String(s).replace(" ", "T"));
    return isNaN(d.getTime()) ? null : d;
  }

  function hhmm(d) {
    return ("0" + d.getHours()).slice(-2) + ":" + ("0" + d.getMinutes()).slice(-2);
  }

  function dayDiff(d) {
    var now = new Date();
    var a = new Date(now.getFullYear(), now.getMonth(), now.getDate());
    var b = new Date(d.getFullYear(), d.getMonth(), d.getDate());
    return Math.round((b - a) / 86400000);
  }

  function fmtWhen(s) {
    var d = parseLocal(s);
    if (!d) return "";
    var diff = dayDiff(d);
    if (diff === 0) return "今天 " + hhmm(d);
    if (diff === 1) return "明天 " + hhmm(d);
    if (diff === 2) return "后天 " + hhmm(d);
    if (diff > 2 && diff < 7) return "周" + WEEK[(d.getDay() + 6) % 7] + " " + hhmm(d);
    if (diff > 300 || d.getFullYear() !== new Date().getFullYear()) {
      return d.getFullYear() + "-" + ("0" + (d.getMonth() + 1)).slice(-2) + "-" +
        ("0" + d.getDate()).slice(-2) + " " + hhmm(d);
    }
    return (d.getMonth() + 1) + "-" + ("0" + d.getDate()).slice(-2) + " " + hhmm(d);
  }

  function fmtShort(s) {
    return String(s || "").slice(5, 16);
  }

  // 每月任务的日期列表：新数据用 doms（可多选），老数据只有单个 dom
  function domsOf(s) {
    var list = (s && s.doms && s.doms.length) ? s.doms.slice() : [((s && s.dom) || 1)];
    var out = [];
    list.forEach(function (d) {
      d = parseInt(d, 10);
      if (d >= 1 && d <= 31 && out.indexOf(d) < 0) out.push(d);
    });
    out.sort(function (a, b) { return a - b; });
    return out.length ? out : [1];
  }

  // 卡片上的日期文案：四个以内全列（带"号"）；更多时列前四个 + 「等 N 天」，省得把卡片撑破
  function domsText(s) {
    var list = domsOf(s);
    if (list.length <= 4) return list.join("、") + " 号";
    return list.slice(0, 4).join("、") + " 等 " + list.length + " 天";
  }

  function scheduleText(t) {
    var s = t.schedule || {};
    if (s.type === "weekly") {
      var days = (s.weekdays || []).map(function (d) { return "周" + WEEK[d]; }).join("、");
      return (days || "每周") + " " + (s.time || "");
    }
    if (s.type === "monthly") {
      return "每月 " + domsText(s) + " " + (s.time || "09:00");
    }
    if (s.type === "once") {
      var dt = parseLocal(s.datetime);
      if (!dt) return "单次";
      var sameYear = dt.getFullYear() === new Date().getFullYear();
      return "单次 " + (sameYear ? String(s.datetime).slice(5, 16) : String(s.datetime).slice(0, 16));
    }
    if (s.type === "interval") return "每 " + (s.minutes || 60) + " 分钟";
    return "每天 " + (s.time || "09:00");
  }

  function minutesOf(hm) {
    var p = String(hm || "00:00").split(":");
    return (parseInt(p[0], 10) || 0) * 60 + (parseInt(p[1], 10) || 0);
  }

  function nextMs(t) {
    var d = parseLocal(t.next_run);
    return d ? d.getTime() : Infinity;
  }

  // 按任务周期归类；单次任务不再按日期分段，全部归到「单次」里
  function isFinished(t) {
    if (t.enabled) return false;
    if (t.finished) return true;
    // 老数据没有 finished 字段时靠「单次 + 推过」判断
    return (t.schedule || {}).type === "once" && !!t.last_run;
  }

  function bucketOf(t) {
    if (!t.enabled) return isFinished(t) ? "terminated" : "paused";
    var s = t.schedule || {};
    if (s.type === "daily") return "daily";
    if (s.type === "weekly") return "weekly";
    if (s.type === "monthly") return "monthly";
    if (s.type === "interval") return "interval";

    var d = parseLocal(t.next_run) || parseLocal(s.datetime);
    if (!d || d.getTime() < Date.now()) return "unscheduled";
    return "once";
  }

  function loadCollapsed() {
    try {
      var raw = localStorage.getItem("barkpush.collapsed");
      return raw ? JSON.parse(raw) : [];
    } catch (e) { return []; }
  }

  function saveCollapsed() {
    try { localStorage.setItem("barkpush.collapsed", JSON.stringify(collapsed)); } catch (e) {}
  }

  // 空分组默认折叠：每天/每周/每月三栏空着时只留一行标题，别让三个空壳占掉半屏。
  // 用户手动点开过的记在 expandedEmpty 里，之后即使还是空也保持展开（否则点了又弹回去）。
  var AUTO_COLLAPSE_EMPTY = { daily: 1, weekly: 1, monthly: 1, interval: 1 };
  var expandedEmpty = loadExpandedEmpty();

  function loadExpandedEmpty() {
    try {
      var raw = localStorage.getItem("barkpush.expandedEmpty");
      return raw ? JSON.parse(raw) : [];
    } catch (e) { return []; }
  }

  function saveExpandedEmpty() {
    try { localStorage.setItem("barkpush.expandedEmpty", JSON.stringify(expandedEmpty)); } catch (e) {}
  }

  function isClosedGroup(key, count) {
    if (collapsed.indexOf(key) >= 0) return true;
    if (count === 0 && AUTO_COLLAPSE_EMPTY[key] && expandedEmpty.indexOf(key) < 0) return true;
    return false;
  }

  /* --------- 乐观更新用的小工具 --------- */
  // 本地刚乐观删掉、请求还没回来的 id；整体替换 state 时不能把它们带回来
  var removedIds = {};
  // 正在保存的占位卡数量，大于 0 时暂停每分钟的自动刷新，避免把占位卡冲掉
  var pendingOps = 0;

  function pad2(n) { return (n < 10 ? "0" : "") + n; }

  function localStamp(d) {
    d = d || new Date();
    return d.getFullYear() + "-" + pad2(d.getMonth() + 1) + "-" + pad2(d.getDate()) + " " +
      pad2(d.getHours()) + ":" + pad2(d.getMinutes()) + ":" + pad2(d.getSeconds());
  }

  // 倒计时是纯前端概念，后端落盘是「单次 + 折算后的时间」。占位卡要按同样规则折算，
  // 卡片上才会显示「单次 12-15 21:30」而不是「单次」两个字。
  function shadowSchedule(sch) {
    var s = {};
    for (var k in sch) s[k] = sch[k];
    if (s.type === "countdown") {
      var add = (parseInt(s.hours, 10) || 0) * 60 + (parseInt(s.minutes, 10) || 0);
      if (add < 1) add = 1;
      var at = new Date(Date.now() + add * 60000);
      at.setSeconds(0, 0);
      s.datetime = localStamp(at);
      s.type = "once";
    }
    return s;
  }

  function recipientName(id) {
    var r = (state.recipients || []).filter(function (x) { return x.id === id; })[0];
    return r ? r.name : "";
  }

  // 点下保存就先生成一张占位卡塞进列表：手机上"点了半天没东西出现"的根源是
  // 卡片要等 POST 回来才重绘，而不是接口慢（实测 ~10ms）。
  function shadowTask(payload) {
    var sch = shadowSchedule(payload.schedule || {});
    return {
      id: "tmp" + Date.now(),
      pending: true,
      name: payload.name || "新任务",
      enabled: payload.enabled !== false,
      recipient_id: payload.recipient_id,
      recipient_name: recipientName(payload.recipient_id),
      server: payload.server,
      key: payload.key,
      title: payload.title,
      body: payload.body,
      level: payload.level,
      group: payload.group,
      sound: payload.sound,
      volume: payload.volume,
      schedule: sch,
      created: localStamp(),
      last_run: "",
      last_result: "",
      last_result_ok: false,
      finished: false,
      next_run: sch.type === "once" ? sch.datetime : ""
    };
  }

  function shadowRecip(payload) {
    return {
      id: "tmpr" + Date.now(),
      pending: true,
      name: payload.name || "新设备",
      server: payload.server,
      key: payload.key
    };
  }

  // 用服务端返回的 state 替换本地状态，但保留：正在保存的占位卡、本地刚删掉还没确认的条目
  function mergeState(next) {
    if (!next) return;
    var shadows = (state.tasks || []).filter(function (t) { return t.pending; });
    var rShadows = (state.recipients || []).filter(function (r) { return r.pending; });
    state = next;
    state.tasks = (state.tasks || []).filter(function (t) { return !removedIds[t.id]; });
    state.recipients = (state.recipients || []).filter(function (r) { return !removedIds[r.id]; });
    shadows.forEach(function (s) { state.tasks.push(s); });
    rShadows.forEach(function (r) { state.recipients.push(r); });
  }

  /* ---------------- 渲染 ---------------- */
  function render() {
    $("version").textContent = "v" + (state.version || "—");
    renderRecipients();
    renderTasks();
    renderHistory();
  }

  function maskKey(k) {
    if (!k) return "未填 Key";
    if (k.length <= 6) return "Key " + k;
    return "Key ····" + k.slice(-4);
  }

  function hostOf(s) {
    return String(s || "").replace(/^https?:\/\//, "").replace(/\/$/, "");
  }

  function renderRecipients() {
    var list = state.recipients || [];
    var box = $("recList");
    if (!list.length) {
      setHTML("recList",
        '<div class="empty rec-empty"><b>还没有接收设备</b>先加一台，任务才有地方可发</div>');
      return;
    }
    setHTML("recList", list.map(function (r, i) {
      return '<div class="rec" data-id="' + esc(r.id) + '">' +
        '<div class="rec-top">' +
          '<span class="rec-name">' + esc(r.name) + "</span>" +
          (i === 0 ? '<span class="tag">默认</span>' : "") +
        "</div>" +
        '<div class="rec-sub">' + esc(hostOf(r.server)) + " · " + esc(maskKey(r.key)) + "</div>" +
        '<div class="rec-acts">' +
          '<button class="btn ghost sm" data-act="test">测试</button>' +
          '<button class="btn ghost sm" data-act="edit">编辑</button>' +
          '<button class="btn ghost sm" data-act="del">删除</button>' +
        "</div>" +
      "</div>";
    }).join(""));
  }

  function taskCard(t) {
    var st = t.schedule || {};
    // 单次任务的卡片已经用「单次 12-28 09:00」表达了时间，不再重复一行「下次」
    var when;
    if (t.pending) {
      when = '<span class="pending-when">保存中…</span>';
    } else if (t.enabled) {
      if (st.type === "once") {
        when = t.next_run ? "" : "<span>时间已过，不会再推</span>";
      } else {
        when = t.next_run
          ? "<span>下次 <b>" + esc(fmtWhen(t.next_run)) + "</b></span>"
          : "<span>未排程</span>";
      }
    } else {
      when = isFinished(t) ? "<span>已终止</span>" : "<span>已暂停</span>";
    }

    var badge = "";
    if (t.last_result) {
      badge = '<span class="badge ' + (t.last_result_ok ? "ok" : "fail") + '">' +
        esc(t.last_result.length > 22 ? t.last_result.slice(0, 22) + "…" : t.last_result) + "</span>";
    }
    var who = t.recipient_name || "默认地址";
    // 占位卡（还在保存）不给按钮：这时候点删除/编辑，操作的是一个服务端还不存在的 id
    var side = t.pending
      ? '<div class="task-side"></div>'
      : '<div class="task-side">' +
          '<button class="sw ' + (t.enabled ? "on" : "") + '" data-act="toggle" title="启用/暂停"></button>' +
          '<div class="act-row">' +
            '<button class="btn ghost sm" data-act="run">立即推送</button>' +
            '<button class="btn ghost sm" data-act="edit">编辑</button>' +
            '<button class="btn ghost sm" data-act="del">删除</button>' +
          "</div>" +
        "</div>";
    return '<div class="task' + (t.enabled ? "" : " off") + (t.pending ? " saving" : "") +
      '" data-level="' + esc(t.level) + '" data-id="' + esc(t.id) + '">' +
      '<div class="task-main">' +
        '<div class="task-top">' +
          '<span class="task-name">' + esc(t.name) + "</span>" +
          '<span class="badge">' + esc(LEVELS[t.level] || t.level) + "</span>" +
          badge +
        "</div>" +
        '<div class="task-meta">' +
          "<span>" + esc(scheduleText(t)) + "</span>" +
          '<span class="who">发给 <b>' + esc(who) + "</b></span>" +
          when +
          (t.last_run ? "<span>上次 " + esc(fmtShort(t.last_run)) + "</span>" : "") +
        "</div>" +
        (t.title || t.body
          ? '<div class="task-body">' + esc([t.title, t.body].filter(Boolean).join(" · ")) + "</div>"
          : "") +
      "</div>" +
      side +
    "</div>";
  }

  function renderTasks() {
    var tasks = (state.tasks || []).slice();
    var box = $("taskGroups");

    if (!tasks.length) {
      setHTML("taskGroups", '<div class="empty"><b>还没有任务</b>点右上角「新建任务」，设好时间它就会自己发</div>');
      $("taskHint").textContent = "单次的排最前，其后是每天 / 每周 / 每月 / 按间隔";
      return;
    }

    $("taskHint").textContent = "共 " + tasks.length + " 个任务，开启后到点自动推送";

    var buckets = {};
    BUCKETS.forEach(function (b) { buckets[b.key] = []; });
    tasks.forEach(function (t) { buckets[bucketOf(t)].push(t); });

    BUCKETS.forEach(function (cfg) {
      buckets[cfg.key].sort(function (a, b) {
        if (cfg.sort === "time") {
          var dt = minutesOf((a.schedule || {}).time) - minutesOf((b.schedule || {}).time);
          if (dt) return dt;
          return nextMs(a) - nextMs(b);
        }
        if (cfg.sort === "dom") {
          var da = domsOf(a.schedule)[0];
          var db = domsOf(b.schedule)[0];
          if (da !== db) return da - db;
          var dm = minutesOf((a.schedule || {}).time) - minutesOf((b.schedule || {}).time);
          if (dm) return dm;
          return nextMs(a) - nextMs(b);
        }
        if (cfg.sort === "last") {
          return String(b.last_run || "").localeCompare(String(a.last_run || ""));
        }
        if (cfg.sort === "week") {
          var wa = (a.schedule && a.schedule.weekdays && a.schedule.weekdays.length)
            ? Math.min.apply(null, a.schedule.weekdays) : 9;
          var wb = (b.schedule && b.schedule.weekdays && b.schedule.weekdays.length)
            ? Math.min.apply(null, b.schedule.weekdays) : 9;
          if (wa !== wb) return wa - wb;
          var t2 = minutesOf((a.schedule || {}).time) - minutesOf((b.schedule || {}).time);
          if (t2) return t2;
          return nextMs(a) - nextMs(b);
        }
        var na = nextMs(a);
        var nb = nextMs(b);
        if (na !== nb) return na - nb;
        return String(a.created || "").localeCompare(String(b.created || ""));
      });
    });

    setHTML("taskGroups", BUCKETS.map(function (b) {
      var items = buckets[b.key];
      // 这几组没内容时不占版面，日常只留每天/每周/按间隔/一次性几栏
      if (!items.length && b.hideEmpty) return "";
      var isClosed = isClosedGroup(b.key, items.length);
      return '<section class="group' + (isClosed ? " closed" : "") + '" data-key="' + b.key + '">' +
        '<button class="group-head" data-key="' + b.key + '" aria-expanded="' + (!isClosed) + '">' +
          '<span class="caret">▾</span>' +
          '<span class="g-title">' + b.title + "</span>" +
          '<span class="g-count">' + items.length + "</span>" +
          '<span class="g-hint">' + b.hint + "</span>" +
        "</button>" +
        '<div class="group-body">' +
          (items.length
            ? items.map(taskCard).join("")
            : '<div class="g-empty">这段时间没有要推送的任务</div>') +
        "</div>" +
      "</section>";
    }).join(""));
  }

  function renderHistory() {
    var hist = state.history || [];
    var box = $("historyList");
    if (!hist.length) {
      setHTML("historyList", '<div class="empty" style="border:none;padding:22px 8px">还没有推送记录</div>');
      return;
    }
    setHTML("historyList", hist.map(function (h) {
      return '<div class="hitem">' +
        '<span class="dot ' + (h.ok ? "" : "fail") + '"></span>' +
        '<span class="t">' + esc(fmtShort(h.time)) + "</span>" +
        '<span class="n">' + esc(h.task || "") + "</span>" +
        (h.recipient ? '<span class="who">→ ' + esc(h.recipient) + "</span>" : "") +
        '<span class="m">' + esc(h.message || "") + "</span>" +
      "</div>";
    }).join(""));
  }

  function reload() {
    return api("/api/state").then(function (d) {
      if (!d || d.error) throw new Error("读取状态失败");
      mergeState(d);
      render();
      var pill = $("statusPill");
      pill.className = "pill";
      pill.innerHTML = "<i></i>服务运行中";
    }).catch(function (e) {
      var pill = $("statusPill");
      pill.className = "pill bad";
      pill.innerHTML = "<i></i>连接失败";
      toast("无法连接服务：" + e.message, true);
    });
  }

  /* ---------------- 任务弹窗 ---------------- */
  function setSched(type) {
    schedType = type;
    Array.prototype.forEach.call($("segType").children, function (b) {
      b.classList.toggle("on", b.dataset.type === type);
    });
    $("schedCountdown").classList.toggle("hide", type !== "countdown");
    $("schedDaily").classList.toggle("hide", type !== "daily");
    $("schedWeekly").classList.toggle("hide", type !== "weekly");
    $("schedMonthly").classList.toggle("hide", type !== "monthly");
    $("schedOnce").classList.toggle("hide", type !== "once");
    $("schedInterval").classList.toggle("hide", type !== "interval");
    // 必须在面板显示之后放位置：藏起来时 scrollTop 会被夹成 0
    refreshPicks();
    if (type === "countdown") updateCdEta();
    if (type === "interval") updateIvEta();
  }

  /* ---------- 时 / 分轮盘（每天·每周·每月·倒计时·按间隔共用一套外观） ----------
     两列纵向滚动，中间那行是选中值；点任意一行直接滚过去，滚动手感交给 scroll-snap。 */
  var WHEEL_ITEM = 36;
  var picks = {};

  function padNum(n) { return (n < 10 ? "0" : "") + n; }

  function makeWheelCol(max, cap, pad, start) {
    var col = document.createElement("div");
    col.className = "wheel-col";
    var wheel = document.createElement("div");
    wheel.className = "wheel";
    var html = '<div class="wheel-pad"></div>';
    for (var v = 0; v <= max; v++) {
      html += '<button type="button" class="wheel-item" data-v="' + v + '">' + (pad ? padNum(v) : String(v)) + "</button>";
    }
    html += '<div class="wheel-pad"></div>';
    wheel.innerHTML = html;
    var capEl = document.createElement("span");
    capEl.className = "wheel-cap";
    capEl.textContent = cap;
    col.appendChild(wheel);
    col.appendChild(capEl);
    return { col: col, wheel: wheel };
  }

  function markWheel(wheel, v) {
    var items = wheel.querySelectorAll(".wheel-item");
    for (var i = 0; i < items.length; i++) {
      items[i].classList.toggle("on", Number(items[i].dataset.v) === v);
    }
  }

  function setWheel(wheel, v, smooth) {
    var top = v * WHEEL_ITEM;
    if (smooth) { wheel.scrollTo({ top: top, behavior: "smooth" }); return; }
    // 面板刚由 display:none 变可见时 scrollHeight 还是 0，直接赋 scrollTop 会被夹成 0；
    // 先读一次 scrollHeight 强制回流，再把位置放上去
    void wheel.scrollHeight;
    wheel.scrollTop = top;
  }

  // opt: { hMax, hCap, mCap, onChange }
  function makePick(host, opt) {
    host.classList.add("pick");
    host.innerHTML = "";
    var h = makeWheelCol(opt.hMax, opt.hCap, false);
    var m = makeWheelCol(59, opt.mCap, true);
    host.appendChild(h.col);
    host.appendChild(m.col);

    var p = { h: 0, m: 0, hMax: opt.hMax, onChange: opt.onChange, hw: h.wheel, mw: m.wheel };

    function clamp(v, max) { return v < 0 ? 0 : v > max ? max : v; }
    function read() {
      // 面板被切走时浏览器会把 scrollTop 清 0 并触发 scroll，这时的 0 不是用户选的值
      if (!p.hw.offsetParent || !p.mw.offsetParent) return;
      p.h = clamp(Math.round(p.hw.scrollTop / WHEEL_ITEM), p.hMax);
      p.m = clamp(Math.round(p.mw.scrollTop / WHEEL_ITEM), 59);
      markWheel(p.hw, p.h);
      markWheel(p.mw, p.m);
      if (p.onChange) p.onChange(p);
    }
    [p.hw, p.mw].forEach(function (w) {
      var t;
      w.addEventListener("scroll", function () {
        clearTimeout(t);
        t = setTimeout(read, 70);
      }, { passive: true });
      w.addEventListener("click", function (e) {
        var b = e.target && e.target.closest ? e.target.closest(".wheel-item") : null;
        if (!b) return;
        setWheel(w, Number(b.dataset.v), true);
      });
    });

    p.set = function (hh, mm) {
      p.h = clamp(hh || 0, p.hMax);
      p.m = clamp(mm || 0, 59);
      p.restore();
    };
    // 面板从 display:none 变可见后，scrollTop 会被浏览器清 0，必须按记下的值再放一次
    p.restore = function () {
      setWheel(p.hw, p.h, false);
      setWheel(p.mw, p.m, false);
      markWheel(p.hw, p.h);
      markWheel(p.mw, p.m);
    };
    p.hhmm = function () { return padNum(p.h) + ":" + padNum(p.m); };
    return p;
  }

  function setPickTime(p, hhmm) {
    var parts = String(hhmm || "").split(":");
    var h = parseInt(parts[0], 10);
    var m = parseInt(parts[1], 10);
    p.set(isNaN(h) ? 9 : h, isNaN(m) ? 0 : m);
  }

  function initPicks() {
    picks.time = makePick($("fTime"), { hMax: 23, hCap: "时", mCap: "分" });
    picks.timeW = makePick($("fTimeW"), { hMax: 23, hCap: "时", mCap: "分" });
    picks.timeM = makePick($("fTimeM"), { hMax: 23, hCap: "时", mCap: "分" });
    picks.cd = makePick($("fCountdown"), { hMax: 72, hCap: "小时", mCap: "分钟", onChange: updateCdEta });
    picks.iv = makePick($("fInterval"), { hMax: 168, hCap: "小时", mCap: "分钟", onChange: updateIvEta });
  }

  function refreshPicks() {
    ["time", "timeW", "timeM", "cd", "iv"].forEach(function (k) {
      if (picks[k]) picks[k].restore();
    });
  }

  function cdParts() { return { hours: picks.cd.h, minutes: picks.cd.m }; }

  function updateIvEta() {
    var box = $("ivEta");
    if (!box) return;
    var total = picks.iv.h * 60 + picks.iv.m;
    box.textContent = total < 1
      ? "至少要 1 分钟，0 小时 0 分钟是推不起来的"
      : "每 " + cdLabel(picks.iv.h, picks.iv.m) + "推送一次（共 " + total + " 分钟），从保存时刻开始算";
  }

  function cdLabel(hours, minutes) {
    var out = "";
    if (hours) out += hours + " 小时";
    if (minutes) out += (out ? " " : "") + minutes + " 分钟";
    return out || "0 分钟";
  }

  function updateCdEta() {
    if (!picks.cd) return;
    var p = cdParts();
    var box = $("cdEta");
    if (!box) return;
    if (p.hours * 60 + p.minutes < 1) {
      box.textContent = "至少要 1 分钟，填 0 小时 0 分钟是不会推的";
      return;
    }
    var at = new Date(Date.now() + (p.hours * 60 + p.minutes) * 60000);
    var pad = function (n) { return (n < 10 ? "0" : "") + n; };
    var sameDay = new Date().toDateString() === at.toDateString();
    var when = sameDay
      ? pad(at.getHours()) + ":" + pad(at.getMinutes())
      : (at.getMonth() + 1) + " 月 " + at.getDate() + " 日 " + pad(at.getHours()) + ":" + pad(at.getMinutes());
    box.textContent = cdLabel(p.hours, p.minutes) + "后推送，约 " + when + "；到点推一次，推完归到「已终止」";
  }

  // 选中「紧急通知」时才弹出音量条，其它级别不弹（iOS 只允许 critical 调音量）
  function setLevel(level, openVolume) {
    Array.prototype.forEach.call($("levelGrid").children, function (el) {
      var on = el.dataset.level === level;
      el.classList.toggle("on", on);
      el.querySelector("input").checked = on;
    });
    if (openVolume && level === "critical") openVolPop();
    else if (level !== "critical") closeVolPop();
  }

  function openVolPop() { $("volPop").classList.remove("hide"); }

  function closeVolPop() { $("volPop").classList.add("hide"); }

  function fillRecipientOptions(selectedId) {
    var sel = $("fRecipient");
    var list = state.recipients || [];
    var html = "";
    if (!list.length) {
      html = '<option value="">还没添加设备</option>';
    } else {
      html = list.map(function (r) {
        return '<option value="' + esc(r.id) + '">' + esc(r.name) + "</option>";
      }).join("");
      html += '<option value="">不指定（用第一台设备）</option>';
    }
    sel.innerHTML = html;
    if (selectedId) {
      sel.value = selectedId;
      if (sel.value !== selectedId) sel.value = list.length ? list[0].id : "";
    }
    $("recipientHint").textContent = list.length
      ? "下拉里都是已保存的设备，换 Key 只要改设备那一条"
      : "在右侧「接收设备」里添加设备后，这里就能直接选";
  }

  function openModal(task) {
    editingId = task ? task.id : null;
    $("modalTitle").textContent = task ? "编辑任务" : "新建任务";
    $("formErr").textContent = "";
    $("btnSaveTask").disabled = false;
    $("btnSaveTask").textContent = "保存任务";

    $("fName").value = task ? task.name : "";
    $("fTitle").value = task ? task.title : "";
    $("fBody").value = task ? task.body : "";
    $("fServer").value = task ? task.server : "";
    $("fKey").value = task ? task.key : "";
    $("fGroup").value = task ? task.group : "";
    $("fSound").value = task ? task.sound : "";
    $("fVolume").value = task && task.volume ? task.volume : 0;
    updateVolumeLabel();
    closeVolPop();
    $("fEnabled").checked = task ? !!task.enabled : true;

    var list = state.recipients || [];
    fillRecipientOptions(task ? task.recipient_id : (list.length ? list[0].id : ""));

    setLevel(task ? task.level : "active");

    var s = (task && task.schedule) || {};
    setSched(s.type || "countdown");
    setPickTime(picks.time, s.time || "09:00");
    setPickTime(picks.timeW, s.time || "09:00");
    setPickTime(picks.timeM, s.time || "09:00");
    var domSel = (s.type === "monthly") ? domsOf(s) : [1];
    var ivTotal = s.type === "interval" && s.minutes > 0 ? s.minutes : 60;
    picks.iv.set(Math.floor(ivTotal / 60), ivTotal % 60);
    updateIvEta();
    picks.cd.set(s.type === "countdown" ? (s.hours || 0) : 1, s.type === "countdown" ? (s.minutes || 0) : 0);
    updateCdEta();
    if (s.datetime) {
      $("fDatetime").value = s.datetime.replace(" ", "T").slice(0, 16);
    } else {
      var d = new Date(Date.now() + 3600 * 1000);
      d.setSeconds(0, 0);
      $("fDatetime").value = new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
    }

    var days = s.weekdays || [];
    Array.prototype.forEach.call($("weekdayBox").children, function (b) {
      b.classList.toggle("on", days.indexOf(Number(b.dataset.d)) >= 0);
    });
    Array.prototype.forEach.call($("domBox").children, function (b) {
      b.classList.toggle("on", domSel.indexOf(Number(b.dataset.dom)) >= 0);
    });

    syncViewport();
    $("mask").classList.add("show");
    modalBody().scrollTop = 0;
    lockScroll();
    // 轮盘在 display:none 里赋值会被夹成 0，弹窗真正显示出来后再放一次位置
    refreshPicks();
  }

  function updateVolumeLabel() {
    var v = parseInt($("fVolume").value, 10) || 0;
    $("fVolumeVal").textContent = v === 0 ? "跟随手机" : v + " / 10";
    var chip = $("volChip");
    chip.textContent = v ? " · 音量 " + v : "";
    chip.classList.toggle("hide", !v);
  }

  function defaultName(schedule, title) {
    var t = String(title || "").trim();
    if (t) return t.slice(0, 24);
    if (schedule.type === "daily") return "每天 " + schedule.time;
    if (schedule.type === "weekly") {
      var days = (schedule.weekdays || []).map(function (d) { return WEEK[d]; }).join("、");
      return "每周" + (days ? days : "") + " " + schedule.time;
    }
    if (schedule.type === "monthly") return "每月 " + schedule.dom + " 号 " + schedule.time;
    if (schedule.type === "countdown") return cdLabel(schedule.hours || 0, schedule.minutes || 0) + "后";
    if (schedule.type === "once") return "单次 " + String(schedule.datetime || "").slice(5, 16);
    return "每 " + schedule.minutes + " 分钟";
  }

  function closeModal() {
    closeVolPop();
    $("mask").classList.remove("show");
    editingId = null;
    unlockScroll();
  }

  function collect() {
    var name = $("fName").value.trim();

    if (!(state.recipients || []).length) {
      $("formErr").textContent = "先到右侧添加一台接收设备";
      return null;
    }

    var schedule = { type: schedType, time: "09:00", weekdays: [], datetime: "", minutes: 60, start: "" };

    if (schedType === "daily") {
      schedule.time = picks.time.hhmm();
    } else if (schedType === "weekly") {
      schedule.time = picks.timeW.hhmm();
      Array.prototype.forEach.call($("weekdayBox").children, function (b) {
        if (b.classList.contains("on")) schedule.weekdays.push(Number(b.dataset.d));
      });
      if (!schedule.weekdays.length) { $("formErr").textContent = "请至少选择一天"; return null; }
    } else if (schedType === "monthly") {
      schedule.time = picks.timeM.hhmm();
      var domPick = [];
      Array.prototype.forEach.call($("domBox").children, function (b) {
        if (b.classList.contains("on")) domPick.push(Number(b.dataset.dom));
      });
      if (!domPick.length) { $("formErr").textContent = "每月至少选一天"; return null; }
      domPick.sort(function (a, b) { return a - b; });
      schedule.doms = domPick;
      schedule.dom = domPick[0];
    } else if (schedType === "countdown") {
      var cp = cdParts();
      if (cp.hours * 60 + cp.minutes < 1) { $("formErr").textContent = "倒计时至少要 1 分钟"; return null; }
      schedule.hours = cp.hours;
      schedule.minutes = cp.minutes;
    } else if (schedType === "once") {
      var v = $("fDatetime").value;
      if (!v) { $("formErr").textContent = "请选择推送时间"; return null; }
      schedule.datetime = v.replace("T", " ");
    } else {
      var m = picks.iv.h * 60 + picks.iv.m;
      if (m < 1) { $("formErr").textContent = "间隔至少要 1 分钟"; return null; }
      schedule.minutes = m;
    }

    var title = $("fTitle").value.trim();
    if (!title) { $("formErr").textContent = "请填写推送标题，手机上显示的就是它"; return null; }
    if (!name) name = defaultName(schedule, title);

    return {
      name: name,
      enabled: $("fEnabled").checked,
      recipient_id: $("fRecipient").value || "",
      server: $("fServer").value.trim(),
      key: $("fKey").value.trim(),
      title: title,
      body: $("fBody").value.trim(),
      level: (document.querySelector('input[name="level"]:checked') || {}).value || "active",
      group: $("fGroup").value.trim(),
      sound: $("fSound").value.trim(),
      volume: parseInt($("fVolume").value, 10) || 0,
      schedule: schedule
    };
  }

  /* ---------------- 设备弹窗 ---------------- */
  function openRecip(rec) {
    editingRecipId = rec ? rec.id : null;
    $("rTitle").textContent = rec ? "编辑设备" : "添加设备";
    $("rErr").textContent = "";
    $("rName").value = rec ? rec.name : "";
    $("rServer").value = rec ? rec.server : "https://api.day.app";
    $("rKey").value = rec ? rec.key : "";
    syncViewport();
    $("rmask").classList.add("show");
    $("rmask").querySelector(".modal-body").scrollTop = 0;
    lockScroll();
  }

  function closeRecip() {
    $("rmask").classList.remove("show");
    editingRecipId = null;
    unlockScroll();
  }

  function saveRecip() {
    var name = $("rName").value.trim();
    var key = $("rKey").value.trim();
    if (!name) { $("rErr").textContent = "给这台设备起个名字"; return; }
    if (!key) { $("rErr").textContent = "Key 不能为空，去 Bark App 首页复制"; return; }

    var payload = { name: name, server: $("rServer").value.trim(), key: key };
    var editing = editingRecipId;
    var req = editing
      ? api("/api/recipients/" + encodeURIComponent(editing), "POST", payload)
      : api("/api/recipients", "POST", payload);

    $("rSave").disabled = true;
    // 和任务弹窗一样：点下就收面板，不等网络；失败再原样放回（编辑要给回 id，别变成新增）
    var backRecip = editing ? { id: editing, name: payload.name, server: payload.server, key: payload.key } : payload;
    closeRecip();

    // 同样的乐观套路：设备卡先画出来（新建插占位卡，编辑就地改）
    var rShadow = null;
    var rBackup = null;
    if (editing) {
      var curR = (state.recipients || []).filter(function (r) { return r.id === editing; })[0];
      if (curR) {
        rBackup = { name: curR.name, server: curR.server, key: curR.key };
        curR.name = payload.name;
        curR.server = payload.server;
        curR.key = payload.key;
        renderRecipients();
      }
    } else {
      rShadow = shadowRecip(payload);
      pendingOps++;
      state.recipients = state.recipients || [];
      state.recipients.push(rShadow);
      renderRecipients();
    }
    var dropShadowR = function () {
      if (!rShadow) return;
      pendingOps--;
      state.recipients = (state.recipients || []).filter(function (r) { return r !== rShadow; });
    };

    req.then(function (d) {
      $("rSave").disabled = false;
      if (!d.ok) {
        dropShadowR();
        if (rBackup) {
          for (var i = 0; i < (state.recipients || []).length; i++) {
            if (state.recipients[i].id === editing) {
              state.recipients[i].name = rBackup.name;
              state.recipients[i].server = rBackup.server;
              state.recipients[i].key = rBackup.key;
              break;
            }
          }
        }
        renderRecipients();
        openRecip(backRecip);
        $("rErr").textContent = d.error || "保存失败";
        toast(d.error || "保存失败", true);
        return;
      }
      dropShadowR();
      mergeState(d.state);
      render();
      toast(editing ? "设备已更新" : "设备已添加");
    }).catch(function () {
      $("rSave").disabled = false;
      dropShadowR();
      if (rBackup) {
        for (var i2 = 0; i2 < (state.recipients || []).length; i2++) {
          if (state.recipients[i2].id === editing) {
            state.recipients[i2].name = rBackup.name;
            state.recipients[i2].server = rBackup.server;
            state.recipients[i2].key = rBackup.key;
            break;
          }
        }
      }
      renderRecipients();
      openRecip(backRecip);
      $("rErr").textContent = "保存失败，请重试";
      toast("保存失败，请重试", true);
    });
  }

  /* ---------------- 事件 ---------------- */
  $("btnNew").addEventListener("click", function () { openModal(null); });
  $("btnClose").addEventListener("click", closeModal);
  $("btnCancel").addEventListener("click", closeModal);
  $("mask").addEventListener("click", function (e) { if (e.target === $("mask")) closeModal(); });

  $("btnAddRecip").addEventListener("click", function () { openRecip(null); });
  $("rClose").addEventListener("click", closeRecip);
  $("rCancel").addEventListener("click", closeRecip);
  $("rmask").addEventListener("click", function (e) { if (e.target === $("rmask")) closeRecip(); });
  $("rSave").addEventListener("click", saveRecip);

  $("segType").addEventListener("click", function (e) {
    var b = e.target.closest("button[data-type]");
    if (b) setSched(b.dataset.type);
  });

  $("levelGrid").addEventListener("click", function (e) {
    var el = e.target.closest(".level-opt");
    if (el) setLevel(el.dataset.level, true);
  });

  $("fVolume").addEventListener("input", updateVolumeLabel);


  // 点到音量条外面就收起，值已经跟着滑杆记下了。
  // 用 click（冒泡末端）而不是 pointerdown，避免先收起、布局一变把这一下点击吃掉
  document.addEventListener("click", function (e) {
    if ($("volPop").classList.contains("hide")) return;
    if (e.target.closest("#volPop")) return;
    if (e.target.closest('.level-opt[data-level="critical"]')) return;
    closeVolPop();
  });

  // 每月几号：1–31 排成网格，可多选（和「每周」选周几是同一种手感的按钮）
  (function () {
    var html = "";
    for (var d = 1; d <= 31; d++) html += '<button type="button" data-dom="' + d + '">' + d + "</button>";
    $("domBox").innerHTML = html;
  })();

  $("weekdayBox").addEventListener("click", function (e) {
    var b = e.target.closest("button[data-d]");
    if (b) b.classList.toggle("on");
  });

  $("domBox").addEventListener("click", function (e) {
    var b = e.target.closest("button[data-dom]");
    if (!b) return;
    b.classList.toggle("on");
    // 是否真的选上了，直接看有没有 on，错误提示也随点消失
    if ($("formErr").textContent === "每月至少选一天") $("formErr").textContent = "";
  });

  $("btnSaveTask").addEventListener("click", function () {
    var payload = collect();
    if (!payload) return;
    var btn = $("btnSaveTask");
    var isEdit = !!editingId;
    var editId = editingId;
    btn.disabled = true;
    btn.textContent = "保存中…";

    // 点下就关弹窗、立刻发请求：手机上等网络往返再关面板，就是"慢半拍"的来源。
    closeModal();

    // 先把结果画进列表，再发请求 —— 新建插一张占位卡，编辑就地把卡片内容换掉。
    // 之前只做到"弹窗立刻关"，卡片还是要等 POST 回来才出现，看起来仍是等很久。
    var shadow = null;
    var backup = null;
    if (isEdit) {
      var cur = (state.tasks || []).filter(function (t) { return t.id === editId; })[0];
      if (cur) {
        backup = JSON.parse(JSON.stringify(cur));
        for (var k in payload) cur[k] = payload[k];
        cur.schedule = shadowSchedule(payload.schedule || {});
        cur.recipient_name = recipientName(payload.recipient_id);
        // 改完周期可能换了栏位，目标栏折叠着就会"改完看不见"，同样先展开
        var nk = bucketOf(cur);
        var nci = collapsed.indexOf(nk);
        if (nci >= 0) { collapsed.splice(nci, 1); saveCollapsed(); }
        var nei = expandedEmpty.indexOf(nk);
        if (nei >= 0) { expandedEmpty.splice(nei, 1); saveExpandedEmpty(); }
        renderTasks();
      }
    } else {
      shadow = shadowTask(payload);
      pendingOps++;
      state.tasks = state.tasks || [];
      state.tasks.push(shadow);
      // 新卡要落在哪一栏，就把那一栏打开：原来被折叠着（不管手动还是空组默认），
      // 加完任务却看不见卡片，比"慢半拍"更让人以为没保存上
      var bk = bucketOf(shadow);
      var ci = collapsed.indexOf(bk);
      if (ci >= 0) { collapsed.splice(ci, 1); saveCollapsed(); }
      var ei2 = expandedEmpty.indexOf(bk);
      if (ei2 >= 0) { expandedEmpty.splice(ei2, 1); saveExpandedEmpty(); }
      renderTasks();
    }

    var dropShadow = function () {
      if (!shadow) return;
      pendingOps--;
      state.tasks = (state.tasks || []).filter(function (t) { return t !== shadow; });
    };

    var req = isEdit
      ? api("/api/tasks/" + encodeURIComponent(editId), "POST", payload)
      : api("/api/tasks", "POST", payload);
    req.then(function (d) {
      btn.disabled = false;
      btn.textContent = "保存任务";
      if (!d.ok) {
        dropShadow();
        if (backup) {
          for (var i = 0; i < (state.tasks || []).length; i++) {
            if (state.tasks[i].id === editId) { state.tasks[i] = backup; break; }
          }
        }
        renderTasks();
        // 失败：把填过的内容原样放回弹窗（不带 id，再点是新建而不是改一条不存在的任务）
        var back = {};
        for (var k2 in payload) back[k2] = payload[k2];
        openModal(isEdit ? Object.assign({ id: editId }, back) : back);
        $("formErr").textContent = d.error || "保存失败";
        toast(d.error || "保存失败", true);
        return;
      }
      dropShadow();
      mergeState(d.state);
      renderTasks();
      toast(isEdit ? "任务已更新" : "任务已创建");
    }).catch(function () {
      btn.disabled = false;
      btn.textContent = "保存任务";
      dropShadow();
      if (backup) {
        for (var i2 = 0; i2 < (state.tasks || []).length; i2++) {
          if (state.tasks[i2].id === editId) { state.tasks[i2] = backup; break; }
        }
      }
      renderTasks();
      openModal(isEdit ? Object.assign({ id: editId }, payload) : payload);
      $("formErr").textContent = "保存失败，请重试";
      toast("保存失败，请重试", true);
    });
  });

  // 分组折叠 + 任务卡操作
  var delTimer = null;
  var delPending = null;
  function resetDelButton(b) {
    if (!b) return;
    delete b.dataset.confirm;
    b.textContent = "删除";
    b.classList.remove("danger");
    if (delPending === b) delPending = null;
  }
  function armDelButton(b) {
    if (delPending && delPending !== b) resetDelButton(delPending);
    delPending = b;
    b.dataset.confirm = "1";
    b.textContent = "确认删除";
    b.classList.add("danger");
    clearTimeout(delTimer);
    delTimer = setTimeout(function () { resetDelButton(b); }, 3000);
  }

  $("taskGroups").addEventListener("click", function (e) {
    var head = e.target.closest(".group-head");
    if (head) {
      var key = head.dataset.key;
      var body = head.parentNode.querySelector(".group-body");
      var isEmpty = !body || !body.querySelector(".task");
      var wasClosed = head.parentNode.classList.contains("closed");
      // 显隐立刻切（不等任何请求），再把状态记下来供下次渲染使用
      head.parentNode.classList.toggle("closed", !wasClosed);
      head.setAttribute("aria-expanded", wasClosed);
      if (wasClosed) {
        var idx = collapsed.indexOf(key);
        if (idx >= 0) collapsed.splice(idx, 1);
        // 空组是"默认折叠"的，用户点开一次就记住，别下次渲染又弹回去
        if (isEmpty && expandedEmpty.indexOf(key) < 0) { expandedEmpty.push(key); saveExpandedEmpty(); }
        saveCollapsed();
      } else {
        if (collapsed.indexOf(key) < 0) collapsed.push(key);
        var ei = expandedEmpty.indexOf(key);
        if (ei >= 0) { expandedEmpty.splice(ei, 1); saveExpandedEmpty(); }
        saveCollapsed();
      }
      htmlCache["taskGroups"] = null;
      return;
    }

    var b = e.target.closest("[data-act]");
    if (!b) return;
    var card = b.closest(".task");
    if (!card) return;
    var id = card.dataset.id;
    var act = b.dataset.act;
    var task = (state.tasks || []).filter(function (t) { return t.id === id; })[0];
    if (!task) return;

    if (act === "toggle") {
      // 乐观：开关先翻面，失败再翻回来。手机上等一次往返才动，手感就是"点了没反应"。
      var want = !task.enabled;
      task.enabled = want;
      if (want) task.finished = false;
      renderTasks();
      api("/api/tasks/" + encodeURIComponent(id), "POST", { enabled: want })
        .then(function (d) {
          // 成功后不再整体替换 state：本地已经是对的，替换反而会把"刚删掉的另一条"带回来
          if (d.ok) { renderTasks(); return; }
          task.enabled = !want;
          renderTasks();
          toast(d.error || "切换失败", true);
        })
        .catch(function () {
          task.enabled = !want;
          renderTasks();
          toast("切换失败，请重试", true);
        });
    } else if (act === "run") {
      b.disabled = true;
      b.textContent = "推送中";
      api("/api/run/" + encodeURIComponent(id), "POST", {}).then(function (d) {
        b.disabled = false;
        b.textContent = "立即推送";
        if (d.state) { mergeState(d.state); render(); }
        toast(d.ok ? "已推送：" + (d.message || "成功") : "推送失败：" + (d.message || ""), !d.ok);
      }).catch(function () {
        b.disabled = false;
        b.textContent = "立即推送";
        toast("推送超时，没收到服务站回复（任务本身不受影响）", true);
      });
    } else if (act === "edit") {
      openModal(task);
    } else if (act === "del") {
      // 两步确认：第一下只把按钮变成「确认删除」，3 秒后自己还原；
      // 不用 confirm()——原生对话框在手机 webview 里要等一次系统弹窗，还会挡住整页。
      if (b.dataset.confirm !== "1") {
        armDelButton(b);
        return;
      }
      clearTimeout(delTimer);
      delPending = null;
      // 乐观：直接从列表里拿掉，请求在后台跑；失败再放回来
      var idx = -1;
      for (var i = 0; i < (state.tasks || []).length; i++) {
        if (state.tasks[i].id === id) { idx = i; break; }
      }
      var removed = idx >= 0 ? state.tasks.splice(idx, 1)[0] : null;
      removedIds[id] = 1;
      renderTasks();
      toast("任务已删除");
      api("/api/delete/" + encodeURIComponent(id), "POST", {}).then(function (d) {
        if (d.ok) { return; }
        if (removed && idx >= 0) state.tasks.splice(idx, 0, removed);
        renderTasks();
        toast(d.error || "删除失败", true);
      }).catch(function () {
        if (removed && idx >= 0) state.tasks.splice(idx, 0, removed);
        renderTasks();
        toast("删除失败，请重试", true);
      });
    }
  });

  // 设备列表操作
  $("recList").addEventListener("click", function (e) {
    var b = e.target.closest("[data-act]");
    if (!b) return;
    var row = b.closest(".rec");
    if (!row) return;
    var id = row.dataset.id;
    var rec = (state.recipients || []).filter(function (r) { return r.id === id; })[0];
    if (!rec) return;

    if (b.dataset.act === "test") {
      b.disabled = true;
      b.textContent = "发送中";
      api("/api/recipients/" + encodeURIComponent(id) + "/test", "POST", {}).then(function (d) {
        b.disabled = false;
        b.textContent = "测试";
        if (d.state) { mergeState(d.state); render(); }
        toast(d.ok ? "测试消息已发到「" + rec.name + "」" : "发送失败：" + (d.message || ""), !d.ok);
      }).catch(function () {
        b.disabled = false;
        b.textContent = "测试";
        toast("测试超时，没收到服务站回复", true);
      });
    } else if (b.dataset.act === "edit") {
      openRecip(rec);
    } else if (b.dataset.act === "del") {
      // 和任务删除一样：两步确认，先点变「确认删除」，再点才真删（不用 confirm()）
      if (b.dataset.confirm !== "1") {
        armDelButton(b);
        return;
      }
      clearTimeout(delTimer);
      delPending = null;
      var idxR = -1;
      for (var ir = 0; ir < (state.recipients || []).length; ir++) {
        if (state.recipients[ir].id === id) { idxR = ir; break; }
      }
      var removedR = idxR >= 0 ? state.recipients.splice(idxR, 1)[0] : null;
      removedIds[id] = 1;
      renderRecipients();
      toast("设备已删除");
      api("/api/recipients/" + encodeURIComponent(id), "DELETE", {}).then(function (d) {
        if (d.ok) { return; }
        if (removedR && idxR >= 0) state.recipients.splice(idxR, 0, removedR);
        renderRecipients();
        toast(d.error || "删除失败", true);
      }).catch(function () {
        if (removedR && idxR >= 0) state.recipients.splice(idxR, 0, removedR);
        renderRecipients();
        toast("删除失败，请重试", true);
      });
    }
  });

  $("btnClear").addEventListener("click", function () {
    var btn = $("btnClear");
    var prev = state.history || [];
    if (!prev.length) { toast("本来就没有推送记录"); return; }

    // 乐观：列表当场清空、按钮变「已清空」，请求在后台跑；失败再整段放回去
    state.history = [];
    renderHistory();
    btn.disabled = true;
    btn.textContent = "已清空";
    toast("已清空 " + prev.length + " 条记录");
    var restore = function () {
      btn.disabled = false;
      btn.textContent = "清空";
    };
    setTimeout(restore, 1500);

    api("/api/history/clear", "POST", {}).then(function (d) {
      if (d.ok) return;
      state.history = prev;
      renderHistory();
      restore();
      toast(d.error || "清空失败", true);
    }).catch(function () {
      state.history = prev;
      renderHistory();
      restore();
      toast("清空失败，请重试", true);
    });
  });

  document.addEventListener("keydown", function (e) {
    if (e.key !== "Escape") return;
    if ($("mask").classList.contains("show")) closeModal();
    if ($("rmask").classList.contains("show")) closeRecip();
  });

  /* 每分钟刷新一次「下次推送」 */
  setInterval(function () {
    if (document.hidden) return;
    if (pendingOps > 0) return; // 有占位卡正在保存，刷新会把它冲掉
    if ($("mask").classList.contains("show") || $("rmask").classList.contains("show")) return;
    api("/api/state").then(function (d) {
      if (d && !d.error) { mergeState(d); render(); }
    }).catch(function () {});
  }, 60000);

  /* 视口变化（旋转、键盘弹出、App 内嵌窗口调整）时同步 --appvh */
  if (window.visualViewport) {
    window.visualViewport.addEventListener("resize", syncViewportSoon);
    window.visualViewport.addEventListener("scroll", syncViewportSoon);
  }
  window.addEventListener("resize", syncViewportSoon);
  window.addEventListener("orientationchange", function () { setTimeout(syncViewport, 150); });
  syncViewport();

  initPicks();
  setPickTime(picks.time, "09:00");
  setPickTime(picks.timeW, "09:00");
  setPickTime(picks.timeM, "09:00");
  picks.cd.set(1, 0);
  picks.iv.set(1, 0);

  reload();
})();
