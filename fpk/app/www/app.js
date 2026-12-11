/* Bark 定时推送 · 前端逻辑 */
(function () {
  "use strict";

  var state = { tasks: [], history: [], bark_server: "", default_key: "" };
  var editingId = null;
  var schedType = "daily";
  var levelMap = {
    active: "时效性通知",
    timeSensitive: "重要警告",
    passive: "静默通知",
    critical: "紧急通知"
  };

  var $ = function (id) { return document.getElementById(id); };

  function api(path, method, body) {
    var opt = {
      method: method || "GET",
      headers: { "Content-Type": "application/json" }
    };
    if (body) opt.body = JSON.stringify(body);
    return fetch(path, opt).then(function (r) {
      return r.json().catch(function () { return { ok: false, error: "服务返回异常" }; });
    });
  }

  var toastTimer = null;
  function toast(msg, isErr) {
    var el = $("toast");
    el.textContent = msg;
    el.className = "toast show" + (isErr ? " err" : "");
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { el.className = "toast"; }, 2600);
  }

  function esc(s) {
    return String(s == null ? "" : s)
      .replace(/&/g, "&amp;").replace(/</g, "&lt;")
      .replace(/>/g, "&gt;").replace(/"/g, "&quot;");
  }

  /* ---------------- 渲染 ---------------- */
  function schedText(t) {
    var s = t.schedule || {};
    var time = s.time || "09:00";
    if (s.type === "once") {
      return "仅一次 · " + (s.datetime || "未设置").replace("T", " ");
    }
    if (s.type === "interval") {
      return "每 " + (s.minutes || 60) + " 分钟";
    }
    if (s.type === "weekly") {
      var names = ["一", "二", "三", "四", "五", "六", "日"];
      var days = (s.weekdays || []).map(function (d) { return "周" + names[d]; });
      return (days.length ? days.join(" ") : "未选星期") + " · " + time;
    }
    return "每天 · " + time;
  }

  function render() {
    $("version").textContent = "v" + (state.version || "1.0.0");
    $("serverInput").value = state.bark_server || "";
    $("keyInput").value = state.default_key || "";

    var list = state.tasks || [];
    $("taskHint").textContent = list.length
      ? "共 " + list.length + " 个任务，开启后到点自动推送"
      : "还没任务，点右侧按钮创建第一条定时推送";

    var box = $("taskList");
    if (!list.length) {
      box.innerHTML = '<div class="empty"><b>暂无推送任务</b>新建一个任务，设定时间与内容，剩下的交给它</div>';
    } else {
      box.innerHTML = list.map(function (t) {
        var badge = "";
        if (t.last_result) {
          badge = '<span class="badge ' + (t.last_result_ok ? "ok" : "fail") + '">' +
            esc(t.last_result.length > 26 ? t.last_result.slice(0, 26) + "…" : t.last_result) + "</span>";
        }
        var next = t.enabled ? (t.next_run ? "下次 <b>" + esc(t.next_run.slice(5, 16)) + "</b>" : "未排程") : "已暂停";
        return '' +
          '<div class="task ' + (t.enabled ? "" : "off") + '" data-level="' + esc(t.level) + '">' +
            '<div class="task-main">' +
              '<div class="task-top">' +
                '<span class="task-name">' + esc(t.name) + "</span>" +
                '<span class="badge">' + esc(levelMap[t.level] || "通知") + "</span>" +
                badge +
              "</div>" +
              '<div class="task-meta">' +
                "<span>" + esc(schedText(t)) + "</span>" +
                "<span>" + next + "</span>" +
                (t.last_result && t.last_run ? "<span>上次 <b>" + esc(t.last_run.slice(5, 16)) + "</b></span>" : "") +
              "</div>" +
              (t.title || t.body
                ? '<div class="task-body">' + esc(t.title || "") + (t.body ? " · " + esc(t.body) : "") + "</div>"
                : "") +
            "</div>" +
            '<div class="task-side">' +
              '<button class="sw ' + (t.enabled ? "on" : "") + '" data-act="toggle" data-id="' + esc(t.id) + '" title="启用/暂停"></button>' +
              '<div class="act-row">' +
                '<button class="btn ghost sm" data-act="run" data-id="' + esc(t.id) + '">立即推送</button>' +
                '<button class="btn ghost sm" data-act="edit" data-id="' + esc(t.id) + '">编辑</button>' +
                '<button class="btn ghost sm" data-act="del" data-id="' + esc(t.id) + '">删除</button>' +
              "</div>" +
            "</div>" +
          "</div>";
      }).join("");
    }

    var hist = state.history || [];
    var hbox = $("historyList");
    if (!hist.length) {
      hbox.innerHTML = '<div class="empty" style="border:none;padding:22px 8px">还没有推送记录</div>';
    } else {
      hbox.innerHTML = hist.map(function (h) {
        return '<div class="hitem">' +
          '<span class="dot ' + (h.ok ? "" : "fail") + '"></span>' +
          '<span class="t">' + esc((h.time || "").slice(5, 16)) + "</span>" +
          '<span class="n">' + esc(h.task || "") + "</span>" +
          '<span class="m">' + esc(h.message || "") + "</span>" +
        "</div>";
      }).join("");
    }
  }

  function reload() {
    return api("/api/state").then(function (d) {
      if (!d || d.error) throw new Error("读取状态失败");
      state = d;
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

  /* ---------------- 弹窗 ---------------- */
  function setSched(type) {
    schedType = type;
    Array.prototype.forEach.call($("segType").children, function (b) {
      b.classList.toggle("on", b.dataset.type === type);
    });
    $("schedDaily").classList.toggle("hide", type !== "daily");
    $("schedWeekly").classList.toggle("hide", type !== "weekly");
    $("schedOnce").classList.toggle("hide", type !== "once");
    $("schedInterval").classList.toggle("hide", type !== "interval");
  }

  function setLevel(level) {
    Array.prototype.forEach.call($("levelGrid").children, function (el) {
      var on = el.dataset.level === level;
      el.classList.toggle("on", on);
      el.querySelector("input").checked = on;
    });
  }

  function openModal(task) {
    editingId = task ? task.id : null;
    $("modalTitle").textContent = task ? "编辑任务" : "新建任务";
    $("formErr").textContent = "";

    $("fName").value = task ? task.name : "";
    $("fTitle").value = task ? task.title : "";
    $("fBody").value = task ? task.body : "";
    $("fServer").value = task ? task.server : "";
    $("fKey").value = task ? task.key : "";
    $("fGroup").value = task ? task.group : "";
    $("fSound").value = task ? task.sound : "";
    $("fEnabled").checked = task ? !!task.enabled : true;

    setLevel(task ? task.level : "active");

    var s = (task && task.schedule) || {};
    setSched(s.type || "daily");
    $("fTime").value = s.time || "09:00";
    $("fTimeW").value = s.time || "09:00";
    $("fMinutes").value = s.minutes || 60;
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

    $("mask").classList.add("show");
  }

  function closeModal() {
    $("mask").classList.remove("show");
    editingId = null;
  }

  function collect() {
    var name = $("fName").value.trim();
    if (!name) { $("formErr").textContent = "请填写任务名称"; return null; }

    var schedule = { type: schedType, time: "09:00", weekdays: [], datetime: "", minutes: 60, start: "" };

    if (schedType === "daily") {
      schedule.time = $("fTime").value || "09:00";
    } else if (schedType === "weekly") {
      schedule.time = $("fTimeW").value || "09:00";
      Array.prototype.forEach.call($("weekdayBox").children, function (b) {
        if (b.classList.contains("on")) schedule.weekdays.push(Number(b.dataset.d));
      });
      if (!schedule.weekdays.length) { $("formErr").textContent = "请至少选择一天"; return null; }
    } else if (schedType === "once") {
      var v = $("fDatetime").value;
      if (!v) { $("formErr").textContent = "请选择推送时间"; return null; }
      schedule.datetime = v.replace("T", " ");
    } else {
      var m = parseInt($("fMinutes").value, 10);
      if (!m || m < 1) { $("formErr").textContent = "间隔分钟数需大于 0"; return null; }
      schedule.minutes = m;
    }

    return {
      name: name,
      enabled: $("fEnabled").checked,
      server: $("fServer").value.trim(),
      key: $("fKey").value.trim(),
      title: $("fTitle").value.trim(),
      body: $("fBody").value.trim(),
      level: (document.querySelector('input[name="level"]:checked') || {}).value || "active",
      group: $("fGroup").value.trim(),
      sound: $("fSound").value.trim(),
      schedule: schedule
    };
  }

  /* ---------------- 事件 ---------------- */
  $("btnNew").addEventListener("click", function () { openModal(null); });
  $("btnClose").addEventListener("click", closeModal);
  $("btnCancel").addEventListener("click", closeModal);
  $("mask").addEventListener("click", function (e) { if (e.target === $("mask")) closeModal(); });

  $("segType").addEventListener("click", function (e) {
    var b = e.target.closest("button[data-type]");
    if (b) setSched(b.dataset.type);
  });

  $("levelGrid").addEventListener("click", function (e) {
    var el = e.target.closest(".level-opt");
    if (el) setLevel(el.dataset.level);
  });

  $("weekdayBox").addEventListener("click", function (e) {
    var b = e.target.closest("button[data-d]");
    if (b) b.classList.toggle("on");
  });

  $("btnSaveTask").addEventListener("click", function () {
    var payload = collect();
    if (!payload) return;
    var btn = $("btnSaveTask");
    btn.disabled = true;
    var req = editingId
      ? api("/api/tasks/" + encodeURIComponent(editingId), "POST", payload)
      : api("/api/tasks", "POST", payload);
    req.then(function (d) {
      btn.disabled = false;
      if (!d.ok) { $("formErr").textContent = d.error || "保存失败"; return; }
      state = d.state;
      render();
      closeModal();
      toast(editingId ? "任务已更新" : "任务已创建");
    }).catch(function () {
      btn.disabled = false;
      $("formErr").textContent = "保存失败，请重试";
    });
  });

  $("taskList").addEventListener("click", function (e) {
    var b = e.target.closest("[data-act]");
    if (!b) return;
    var id = b.dataset.id;
    var act = b.dataset.act;
    var task = (state.tasks || []).filter(function (t) { return t.id === id; })[0];

    if (act === "toggle") {
      api("/api/tasks/" + encodeURIComponent(id), "POST", { enabled: !task.enabled })
        .then(function (d) { if (d.ok) { state = d.state; render(); } });
    } else if (act === "run") {
      b.disabled = true;
      b.textContent = "推送中";
      api("/api/run/" + encodeURIComponent(id), "POST", {}).then(function (d) {
        if (d.state) { state = d.state; render(); }
        toast(d.ok ? "已推送：" + (d.message || "成功") : "推送失败：" + (d.message || ""), !d.ok);
      });
    } else if (act === "edit") {
      openModal(task);
    } else if (act === "del") {
      if (!confirm("确定删除任务「" + task.name + "」？")) return;
      api("/api/delete/" + encodeURIComponent(id), "POST", {}).then(function (d) {
        if (d.ok) { state = d.state; render(); toast("任务已删除"); }
      });
    }
  });

  $("btnSaveSettings").addEventListener("click", function () {
    var btn = this;
    btn.disabled = true;
    api("/api/settings", "POST", {
      bark_server: $("serverInput").value.trim(),
      default_key: $("keyInput").value.trim()
    }).then(function (d) {
      btn.disabled = false;
      if (d.ok) { state = d.state; render(); toast("设置已保存"); }
      else toast(d.error || "保存失败", true);
    }).catch(function () { btn.disabled = false; toast("保存失败", true); });
  });

  $("btnTest").addEventListener("click", function () {
    var btn = this;
    btn.disabled = true;
    btn.textContent = "发送中";
    api("/api/test", "POST", {
      server: $("serverInput").value.trim(),
      key: $("keyInput").value.trim(),
      title: "Bark 定时推送 · 测试",
      body: "如果你看到这条消息，说明 NAS 已经能推送到手机了。",
      level: "active"
    }).then(function (d) {
      btn.disabled = false;
      btn.textContent = "测试推送";
      if (d.state) { state = d.state; render(); }
      toast(d.ok ? "测试消息已发送，请看手机" : "发送失败：" + (d.message || ""), !d.ok);
    }).catch(function () {
      btn.disabled = false;
      btn.textContent = "测试推送";
      toast("发送失败", true);
    });
  });

  $("btnClear").addEventListener("click", function () {
    api("/api/history/clear", "POST", {}).then(function (d) {
      if (d.ok) { state = d.state; render(); toast("记录已清空"); }
    });
  });

  document.addEventListener("keydown", function (e) {
    if (e.key === "Escape" && $("mask").classList.contains("show")) closeModal();
  });

  /* 每分钟刷新「下次推送」时间 */
  setInterval(function () {
    if (!document.hidden && !$("mask").classList.contains("show")) {
      api("/api/state").then(function (d) {
        if (d && !d.error) { state = d; render(); }
      }).catch(function () {});
    }
  }, 60000);

  reload();
})();
