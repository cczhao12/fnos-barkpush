#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""
Bark 定时推送 - 飞牛 fnOS 应用服务端
仅使用 Python 标准库，无需额外依赖。

职责：
  1. 提供图形化配置界面（app/www 静态文件）
  2. 保存 Bark 服务器地址 / 设备 Key / 定时任务
  3. 后台调度线程到点推送，并记录推送结果
"""

import json
import os
import re
import socket
import sys
import threading
import time
import traceback
import urllib.parse
import urllib.request
from datetime import datetime, timedelta
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

APP_DIR = os.environ.get("TRIM_APPDEST", "/var/apps/barkpush/target")
VAR_DIR = os.environ.get("TRIM_PKGVAR", "/var/apps/barkpush/var")
ETC_DIR = os.environ.get("TRIM_PKGETC", "/var/apps/barkpush/etc")
VERSION = os.environ.get("TRIM_APPVER", "1.0.1")


def resolve_port(default=8317):
    """端口优先级：环境变量 > 安装时写入的 settings.conf > 默认值"""
    env = (os.environ.get("TRIM_SERVICE_PORT") or "").strip()
    if env.isdigit() and 1 <= int(env) <= 65535:
        return int(env)
    try:
        with open(os.path.join(ETC_DIR, "settings.conf"), "r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if line.startswith("PORT") and "=" in line:
                    val = line.split("=", 1)[1].strip()
                    if val.isdigit() and 1 <= int(val) <= 65535:
                        return int(val)
    except Exception:
        pass
    return default


PORT = resolve_port()

WWW_DIR = os.path.join(APP_DIR, "www")
if not os.path.isdir(WWW_DIR):
    WWW_DIR = os.path.join(os.path.dirname(os.path.abspath(__file__)), "www")

CONFIG_PATH = os.path.join(VAR_DIR, "config.json")
LOG_PATH = os.path.join(VAR_DIR, "app.log")

LEVELS = ("active", "timeSensitive", "passive", "critical")
GRACE_SECONDS = 6 * 3600  # 错过超过 6 小时就不再补推

_lock = threading.RLock()


# --------------------------------------------------------------------------- #
# 配置读写
# --------------------------------------------------------------------------- #
def default_config():
    return {
        "bark_server": "https://api.day.app",
        "default_key": "",
        "tasks": [],
        "history": [],
    }


def load_config():
    with _lock:
        if not os.path.isfile(CONFIG_PATH):
            return default_config()
        try:
            with open(CONFIG_PATH, "r", encoding="utf-8") as f:
                data = json.load(f)
        except Exception:
            log("配置文件损坏，已回退为默认配置")
            return default_config()
        cfg = default_config()
        cfg.update(data if isinstance(data, dict) else {})
        if not isinstance(cfg.get("tasks"), list):
            cfg["tasks"] = []
        if not isinstance(cfg.get("history"), list):
            cfg["history"] = []
        return cfg


def save_config(cfg):
    with _lock:
        os.makedirs(VAR_DIR, exist_ok=True)
        tmp = CONFIG_PATH + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(cfg, f, ensure_ascii=False, indent=2)
        os.replace(tmp, CONFIG_PATH)
        try:
            os.chmod(CONFIG_PATH, 0o600)
        except Exception:
            pass


def log(msg):
    try:
        os.makedirs(VAR_DIR, exist_ok=True)
        with open(LOG_PATH, "a", encoding="utf-8") as f:
            f.write("%s - %s\n" % (datetime.now().strftime("%Y-%m-%d %H:%M:%S"), msg))
    except Exception:
        pass


# --------------------------------------------------------------------------- #
# Bark 推送
# --------------------------------------------------------------------------- #
def normalize_server(server):
    s = (server or "").strip()
    if not s:
        s = "https://api.day.app"
    if not re.match(r"^https?://", s, re.I):
        s = "https://" + s
    return s.rstrip("/")


def render_template(text):
    now = datetime.now()
    weekday_cn = "一二三四五六日"[now.weekday()]
    try:
        host = socket.gethostname()
    except Exception:
        host = "fnOS"
    repl = {
        "{{date}}": now.strftime("%Y-%m-%d"),
        "{{time}}": now.strftime("%H:%M"),
        "{{datetime}}": now.strftime("%Y-%m-%d %H:%M"),
        "{{weekday}}": "星期" + weekday_cn,
        "{{host}}": host,
    }
    out = text or ""
    for k, v in repl.items():
        out = out.replace(k, v)
    return out


def bark_push(server, key, title, body, level="active", group="", sound="", icon="", url=""):
    """返回 (是否成功, 提示信息)"""
    key = (key or "").strip()
    if not key:
        return False, "未填写 Bark 设备 Key"
    base = normalize_server(server)
    level = level if level in LEVELS else "active"

    payload = {"device_key": key, "title": title, "body": body, "level": level}
    if group:
        payload["group"] = group
    if sound:
        payload["sound"] = sound
    if icon:
        payload["icon"] = icon
    if url:
        payload["url"] = url

    last_err = ""
    # 首选 POST /push（新版 Bark，支持长文本）
    try:
        req = urllib.request.Request(
            base + "/push",
            data=json.dumps(payload, ensure_ascii=False).encode("utf-8"),
            headers={"Content-Type": "application/json; charset=utf-8"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=12) as resp:
            raw = resp.read().decode("utf-8", "replace")
        data = json.loads(raw) if raw.strip().startswith("{") else {}
        if data.get("code") == 200:
            return True, "推送成功"
        last_err = str(data.get("message") or raw[:200] or "服务端返回异常")
    except Exception as e:
        last_err = "%s: %s" % (type(e).__name__, e)

    # 回退 GET /{key}/{title}/{body}，兼容旧版 Bark 服务端
    try:
        q = {"level": level}
        if group:
            q["group"] = group
        if sound:
            q["sound"] = sound
        if icon:
            q["icon"] = icon
        if url:
            q["url"] = url
        path = "/%s/%s/%s" % (
            urllib.parse.quote(key, safe=""),
            urllib.parse.quote(title or "", safe=""),
            urllib.parse.quote(body or "", safe=""),
        )
        full = base + path + "?" + urllib.parse.urlencode(q)
        req = urllib.request.Request(full, headers={"User-Agent": "barkpush-fnos/1.0"})
        with urllib.request.urlopen(req, timeout=12) as resp:
            raw = resp.read().decode("utf-8", "replace")
        data = json.loads(raw) if raw.strip().startswith("{") else {}
        if data.get("code") == 200:
            return True, "推送成功"
        return False, str(data.get("message") or last_err or "推送失败")
    except Exception as e:
        return False, "%s（POST 结果：%s）" % (e, last_err)


# --------------------------------------------------------------------------- #
# 时间调度
# --------------------------------------------------------------------------- #
def parse_hm(s, default=(9, 0)):
    try:
        m = re.match(r"^(\d{1,2}):(\d{2})$", (s or "").strip())
        if m:
            h, mi = int(m.group(1)), int(m.group(2))
            if 0 <= h <= 23 and 0 <= mi <= 59:
                return h, mi
    except Exception:
        pass
    return default


def parse_dt(s):
    s = (s or "").strip().replace("T", " ")
    for fmt in ("%Y-%m-%d %H:%M:%S", "%Y-%m-%d %H:%M", "%Y/%m/%d %H:%M"):
        try:
            return datetime.strptime(s, fmt)
        except Exception:
            continue
    return None


def prev_occurrence(task, now):
    """返回最近一个「应触发时刻」（<= now），没有则 None"""
    st = task.get("schedule") or {}
    typ = st.get("type", "daily")
    h, mi = parse_hm(st.get("time"))

    if typ == "once":
        dt = parse_dt(st.get("datetime"))
        return dt if dt and dt <= now else None

    if typ == "interval":
        try:
            minutes = max(1, int(st.get("minutes") or 60))
        except Exception:
            minutes = 60
        start = parse_dt(st.get("start")) or datetime.now().replace(second=0, microsecond=0)
        if start > now:
            return None
        k = int((now - start).total_seconds() // (minutes * 60))
        return start + timedelta(minutes=minutes * k)

    if typ == "weekly":
        days = st.get("weekdays") or []
        days = [int(d) for d in days if str(d).strip().isdigit()]
        if not days:
            return None
        for offset in range(0, 8):
            day = (now - timedelta(days=offset)).date()
            if day.weekday() in days:
                dt = datetime(day.year, day.month, day.day, h, mi)
                if dt <= now:
                    return dt
        return None

    # daily
    dt = datetime(now.year, now.month, now.day, h, mi)
    if dt <= now:
        return dt
    return dt - timedelta(days=1)


def next_occurrence(task, now):
    st = task.get("schedule") or {}
    typ = st.get("type", "daily")
    h, mi = parse_hm(st.get("time"))

    if typ == "once":
        dt = parse_dt(st.get("datetime"))
        return dt if dt and dt > now else None

    if typ == "interval":
        try:
            minutes = max(1, int(st.get("minutes") or 60))
        except Exception:
            minutes = 60
        start = parse_dt(st.get("start")) or now.replace(second=0, microsecond=0)
        if start > now:
            return start
        k = int((now - start).total_seconds() // (minutes * 60)) + 1
        return start + timedelta(minutes=minutes * k)

    if typ == "weekly":
        days = st.get("weekdays") or []
        days = [int(d) for d in days if str(d).strip().isdigit()]
        if not days:
            return None
        for offset in range(0, 8):
            day = (now + timedelta(days=offset)).date()
            if day.weekday() in days:
                dt = datetime(day.year, day.month, day.day, h, mi)
                if dt > now:
                    return dt
        return None

    dt = datetime(now.year, now.month, now.day, h, mi)
    return dt if dt > now else dt + timedelta(days=1)


def add_history(cfg, item):
    hist = cfg.get("history") or []
    hist.insert(0, item)
    cfg["history"] = hist[:120]


def execute_task(task, reason="定时"):
    """真正执行一次推送"""
    cfg = load_config()
    title = render_template(task.get("title") or "Bark 定时推送")
    body = render_template(task.get("body") or "")
    key = (task.get("key") or "").strip() or cfg.get("default_key", "")
    server = (task.get("server") or "").strip() or cfg.get("bark_server", "")
    ok, msg = bark_push(
        server,
        key,
        title,
        body,
        level=task.get("level", "active"),
        group=task.get("group", ""),
        sound=task.get("sound", ""),
        icon=task.get("icon", ""),
    )
    now_str = datetime.now().strftime("%Y-%m-%d %H:%M:%S")
    with _lock:
        cur = load_config()
        for t in cur.get("tasks", []):
            if t.get("id") == task.get("id"):
                t["last_run"] = now_str
                t["last_result"] = ("成功" if ok else "失败") + "：" + msg
                t["last_result_ok"] = bool(ok)
        add_history(
            cur,
            {
                "time": now_str,
                "task": task.get("name") or task.get("id"),
                "title": title,
                "body": body[:200],
                "level": task.get("level", "active"),
                "ok": bool(ok),
                "message": msg,
                "reason": reason,
            },
        )
        save_config(cur)
    log("推送[%s] %s -> %s" % (reason, task.get("name"), msg))
    return ok, msg


def scheduler_loop():
    time.sleep(3)
    while True:
        try:
            now = datetime.now()
            cfg = load_config()
            for task in list(cfg.get("tasks", [])):
                if not task.get("enabled", True):
                    continue
                prev = prev_occurrence(task, now)
                if not prev:
                    continue
                last = parse_dt(task.get("last_run"))
                if last and last >= prev:
                    continue
                if (now - prev).total_seconds() > GRACE_SECONDS:
                    # 错过太久，记录一次但不再补推
                    with _lock:
                        cur = load_config()
                        for t in cur.get("tasks", []):
                            if t.get("id") == task.get("id"):
                                t["last_run"] = now.strftime("%Y-%m-%d %H:%M:%S")
                                t["last_result"] = "错过推送时间，已跳过"
                                t["last_result_ok"] = False
                        save_config(cur)
                    log("跳过 %s：错过 %s" % (task.get("name"), prev))
                    continue
                execute_task(task, reason="定时")
                if (task.get("schedule") or {}).get("type") == "once":
                    with _lock:
                        cur = load_config()
                        for t in cur.get("tasks", []):
                            if t.get("id") == task.get("id"):
                                t["enabled"] = False
                        save_config(cur)
        except Exception:
            log("调度线程异常：" + traceback.format_exc())
        time.sleep(15)


# --------------------------------------------------------------------------- #
# HTTP 服务
# --------------------------------------------------------------------------- #
MIME = {
    ".html": "text/html; charset=utf-8",
    ".js": "application/javascript; charset=utf-8",
    ".css": "text/css; charset=utf-8",
    ".png": "image/png",
    ".svg": "image/svg+xml",
    ".json": "application/json; charset=utf-8",
    ".ico": "image/x-icon",
}


def public_state():
    cfg = load_config()
    now = datetime.now()
    tasks = []
    for t in cfg.get("tasks", []):
        item = dict(t)
        nx = next_occurrence(t, now) if t.get("enabled", True) else None
        item["next_run"] = nx.strftime("%Y-%m-%d %H:%M:%S") if nx else ""
        tasks.append(item)
    return {
        "version": VERSION,
        "now": now.strftime("%Y-%m-%d %H:%M:%S"),
        "bark_server": cfg.get("bark_server", ""),
        "default_key": cfg.get("default_key", ""),
        "tasks": tasks,
        "history": (cfg.get("history") or [])[:40],
    }


class Handler(BaseHTTPRequestHandler):
    server_version = "BarkPush/1.0"
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):  # 降噪
        return

    # ---------- helpers ----------
    def _send(self, code, body, ctype="application/json; charset=utf-8", extra=None):
        if isinstance(body, (dict, list)):
            body = json.dumps(body, ensure_ascii=False).encode("utf-8")
        elif isinstance(body, str):
            body = body.encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.end_headers()
        try:
            self.wfile.write(body)
        except Exception:
            pass

    def _json(self, obj, code=200):
        self._send(code, obj)

    def _read_json(self):
        length = int(self.headers.get("Content-Length") or 0)
        if length <= 0:
            return {}
        raw = self.rfile.read(length)
        try:
            return json.loads(raw.decode("utf-8"))
        except Exception:
            return {}

    def _static(self, path):
        rel = path.lstrip("/")
        if not rel or rel == "index.html":
            rel = "index.html"
        full = os.path.normpath(os.path.join(WWW_DIR, rel))
        if not full.startswith(os.path.normpath(WWW_DIR)) or not os.path.isfile(full):
            self._send(404, "Not Found", "text/plain; charset=utf-8")
            return
        ext = os.path.splitext(full)[1].lower()
        with open(full, "rb") as f:
            data = f.read()
        self._send(200, data, MIME.get(ext, "application/octet-stream"))

    # ---------- routes ----------
    def do_GET(self):
        parsed = urllib.parse.urlparse(self.path)
        path = parsed.path
        try:
            if path == "/api/state":
                self._json(public_state())
            elif path == "/api/ping":
                self._json({"ok": True, "time": datetime.now().strftime("%Y-%m-%d %H:%M:%S")})
            elif path.startswith("/api/"):
                self._json({"ok": False, "error": "not found"}, 404)
            else:
                self._static(path)
        except Exception:
            log("GET 异常：" + traceback.format_exc())
            self._json({"ok": False, "error": "internal error"}, 500)

    def do_POST(self):
        parsed = urllib.parse.urlparse(self.path)
        path = parsed.path
        try:
            if path == "/api/settings":
                body = self._read_json()
                with _lock:
                    cfg = load_config()
                    cfg["bark_server"] = normalize_server(body.get("bark_server"))
                    cfg["default_key"] = (body.get("default_key") or "").strip()
                    save_config(cfg)
                self._json({"ok": True, "state": public_state()})

            elif path == "/api/tasks":
                body = self._read_json()
                task = normalize_task(body)
                now = datetime.now()
                with _lock:
                    cfg = load_config()
                    task["id"] = "t%d" % int(time.time() * 1000)
                    task["created"] = now.strftime("%Y-%m-%d %H:%M:%S")
                    # 新建任务时若「上一次计划时间」已过去较久，先标记掉，
                    # 避免刚建好就立刻补推一条过期的通知
                    prev = prev_occurrence(task, now)
                    if prev and (now - prev).total_seconds() > 120:
                        task["last_run"] = task["created"]
                    cfg.setdefault("tasks", []).append(task)
                    save_config(cfg)
                self._json({"ok": True, "state": public_state()})

            elif path.startswith("/api/tasks/"):
                task_id = path.split("/")[-1]
                body = self._read_json()
                with _lock:
                    cfg = load_config()
                    found = None
                    for t in cfg.get("tasks", []):
                        if t.get("id") == task_id:
                            merged = normalize_task({**t, **body})
                            merged["id"] = task_id
                            merged["created"] = t.get("created", "")
                            t.clear()
                            t.update(merged)
                            found = t
                            break
                    save_config(cfg)
                if not found:
                    self._json({"ok": False, "error": "任务不存在"}, 404)
                else:
                    self._json({"ok": True, "state": public_state()})

            elif path == "/api/test":
                body = self._read_json()
                with _lock:
                    cfg = load_config()
                server = (body.get("server") or "").strip() or cfg.get("bark_server", "")
                key = (body.get("key") or "").strip() or cfg.get("default_key", "")
                title = render_template(body.get("title") or "Bark 测试推送")
                text = render_template(body.get("body") or "来自飞牛 NAS 的 Bark 定时推送测试消息。")
                ok, msg = bark_push(server, key, title, text, level=body.get("level", "active"))
                with _lock:
                    cur = load_config()
                    add_history(
                        cur,
                        {
                            "time": datetime.now().strftime("%Y-%m-%d %H:%M:%S"),
                            "task": "测试推送",
                            "title": title,
                            "body": text[:200],
                            "level": body.get("level", "active"),
                            "ok": bool(ok),
                            "message": msg,
                            "reason": "手动测试",
                        },
                    )
                    save_config(cur)
                self._json({"ok": bool(ok), "message": msg, "state": public_state()})

            elif path.startswith("/api/run/"):
                task_id = path.split("/")[-1]
                with _lock:
                    cfg = load_config()
                task = next((t for t in cfg.get("tasks", []) if t.get("id") == task_id), None)
                if not task:
                    self._json({"ok": False, "error": "任务不存在"}, 404)
                else:
                    ok, msg = execute_task(task, reason="立即推送")
                    self._json({"ok": bool(ok), "message": msg, "state": public_state()})

            elif path.startswith("/api/delete/"):
                task_id = path.split("/")[-1]
                with _lock:
                    cfg = load_config()
                    cfg["tasks"] = [t for t in cfg.get("tasks", []) if t.get("id") != task_id]
                    save_config(cfg)
                self._json({"ok": True, "state": public_state()})

            elif path == "/api/history/clear":
                with _lock:
                    cfg = load_config()
                    cfg["history"] = []
                    save_config(cfg)
                self._json({"ok": True, "state": public_state()})

            else:
                self._json({"ok": False, "error": "not found"}, 404)
        except Exception:
            log("POST 异常：" + traceback.format_exc())
            self._json({"ok": False, "error": "internal error"}, 500)

    def do_DELETE(self):
        parsed = urllib.parse.urlparse(self.path)
        path = parsed.path
        if path.startswith("/api/tasks/"):
            task_id = path.split("/")[-1]
            with _lock:
                cfg = load_config()
                cfg["tasks"] = [t for t in cfg.get("tasks", []) if t.get("id") != task_id]
                save_config(cfg)
            self._json({"ok": True, "state": public_state()})
        else:
            self._json({"ok": False, "error": "not found"}, 404)


def normalize_task(body):
    st = body.get("schedule") or {}
    typ = st.get("type") if st.get("type") in ("daily", "weekly", "once", "interval") else "daily"
    weekdays = []
    for d in st.get("weekdays") or []:
        try:
            v = int(d)
            if 0 <= v <= 6:
                weekdays.append(v)
        except Exception:
            pass
    try:
        minutes = max(1, int(st.get("minutes") or 60))
    except Exception:
        minutes = 60
    return {
        "name": (body.get("name") or "未命名任务").strip()[:60],
        "enabled": bool(body.get("enabled", True)),
        "server": (body.get("server") or "").strip(),
        "key": (body.get("key") or "").strip(),
        "title": (body.get("title") or "").strip()[:120],
        "body": (body.get("body") or "").strip()[:2000],
        "level": body.get("level") if body.get("level") in LEVELS else "active",
        "group": (body.get("group") or "").strip()[:60],
        "sound": (body.get("sound") or "").strip()[:60],
        "icon": (body.get("icon") or "").strip()[:300],
        "schedule": {
            "type": typ,
            "time": st.get("time") or "09:00",
            "weekdays": sorted(set(weekdays)),
            "datetime": st.get("datetime") or "",
            "minutes": minutes,
            "start": st.get("start") or "",
        },
    }


def main():
    os.makedirs(VAR_DIR, exist_ok=True)
    cfg = load_config()
    save_config(cfg)
    threading.Thread(target=scheduler_loop, daemon=True).start()

    httpd = ThreadingHTTPServer(("0.0.0.0", PORT), Handler)
    log("barkpush 已启动，监听 0.0.0.0:%d，数据目录 %s" % (PORT, VAR_DIR))
    try:
        httpd.serve_forever()
    except KeyboardInterrupt:
        pass
    finally:
        httpd.server_close()


if __name__ == "__main__":
    main()
