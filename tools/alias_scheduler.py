#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""iCloud 隐藏邮箱 · 单账号限频调度器

只调用本地 iCloud_Distribution 的 HTTP API，不直接请求 Apple 接口。
默认每 10–15 分钟随机创建 1 个别名，每天最多 20 个；达到上限后自动
停到第二天 00:05 左右。

用法:
  python3 tools/alias_scheduler.py --check     # 检查登录与账号
  python3 tools/alias_scheduler.py --status    # 查看今日计数
  python3 tools/alias_scheduler.py --dry-run   # 只打印下一步计划
  python3 tools/alias_scheduler.py             # 常驻运行
  python3 tools/alias_scheduler.py --once      # 立即创建 1 个（调试用）

配置写在 tools/scheduler.env（不会提交到 git）。
"""

import argparse
import datetime as dt
import http.cookiejar
import json
import os
import random
import time
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
STATE_DIR = ROOT / "state"
STATE_FILE = STATE_DIR / "scheduler_state.json"
LOG_FILE = STATE_DIR / "scheduler.log"
ENV_FILE = Path(__file__).resolve().parent / "scheduler.env"

DEFAULTS = {
    "HME_BASE_URL": "http://127.0.0.1:8081",
    "HME_USERNAME": "",
    "HME_PASSWORD": "",
    "HME_ACCOUNT_ID": "",
    "HME_MIN_INTERVAL_MIN": "10",
    "HME_MAX_INTERVAL_MIN": "15",
    "HME_DAILY_LIMIT": "20",
    "HME_LABEL_PREFIX": "auto",
}


def load_env():
    values = dict(DEFAULTS)
    if ENV_FILE.exists():
        for raw in ENV_FILE.read_text(encoding="utf-8").splitlines():
            line = raw.strip()
            if not line or line.startswith("#") or "=" not in line:
                continue
            key, val = line.split("=", 1)
            values[key.strip()] = val.strip().strip('"').strip("'")
    for key in DEFAULTS:
        if os.environ.get(key):
            values[key] = os.environ[key]
    return values


def log(msg):
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    line = f"[{dt.datetime.now().strftime('%Y-%m-%d %H:%M:%S')}] {msg}"
    print(line, flush=True)
    try:
        with open(LOG_FILE, "a", encoding="utf-8") as f:
            f.write(line + "\n")
    except OSError:
        pass


def today():
    return dt.date.today().isoformat()


def empty_state():
    return {"date": today(), "count": 0, "last_created_at": "", "created": []}


def load_state():
    if STATE_FILE.exists():
        try:
            return json.loads(STATE_FILE.read_text(encoding="utf-8"))
        except (OSError, json.JSONDecodeError):
            pass
    return empty_state()


def save_state(state):
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    tmp = STATE_FILE.with_suffix(".tmp")
    tmp.write_text(json.dumps(state, ensure_ascii=False, indent=2), encoding="utf-8")
    os.replace(tmp, STATE_FILE)


def normalize_state(state):
    if state.get("date") != today():
        state = empty_state()
        save_state(state)
    return state


class ApiError(Exception):
    pass


class Client:
    def __init__(self, base):
        self.base = base.rstrip("/")
        self.jar = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.jar))

    def request(self, method, path, payload=None, timeout=30):
        data = None
        headers = {"Accept": "application/json"}
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(self.base + path, data=data, headers=headers, method=method)
        try:
            with self.opener.open(req, timeout=timeout) as resp:
                raw = resp.read().decode("utf-8", "replace")
                code = resp.status
        except urllib.error.HTTPError as e:
            raw = e.read().decode("utf-8", "replace")
            code = e.code
        except (urllib.error.URLError, TimeoutError, OSError) as e:
            raise ApiError(f"无法连接 {self.base}: {e}") from e
        try:
            body = json.loads(raw)
        except json.JSONDecodeError:
            raise ApiError(f"HTTP {code}: 返回不是 JSON: {raw[:200]}")
        return code, body

    def login(self, username, password):
        code, body = self.request("POST", "/api/ui/login", {"username": username, "password": password})
        if code != 200 or not body.get("success"):
            raise ApiError(f"登录失败: {body.get('message') or code}")
        log("后台登录成功")

    def accounts(self):
        code, body = self.request("GET", "/api/accounts")
        if code != 200 or not body.get("success"):
            raise ApiError(f"读取账号失败: {body.get('message') or code}")
        return body.get("data") or []

    def create_alias(self, account_id, label):
        return self.request("POST", "/api/create", {"account_id": account_id, "label": label})


def pick_account(accounts, wanted):
    if wanted:
        for acc in accounts:
            if acc.get("id") == wanted:
                return acc
        raise ApiError(f"找不到账号 {wanted}")
    if len(accounts) == 1:
        return accounts[0]
    ids = ", ".join(f"{a.get('id')}({a.get('name')})" for a in accounts)
    raise ApiError(f"检测到 {len(accounts)} 个账号，请在 tools/scheduler.env 设置 HME_ACCOUNT_ID。可选: {ids}")


def parse_float(cfg, key, default):
    try:
        return float(cfg.get(key, default))
    except (TypeError, ValueError):
        return float(default)


def main():
    parser = argparse.ArgumentParser(description="iCloud 隐藏邮箱单账号限频调度器")
    parser.add_argument("--check", action="store_true", help="检查登录和账号，不创建")
    parser.add_argument("--status", action="store_true", help="查看今日计数")
    parser.add_argument("--dry-run", action="store_true", help="只打印下一步计划")
    parser.add_argument("--once", action="store_true", help="立即创建 1 个（忽略间隔）")
    parser.add_argument("--min-interval", type=float, help="最小间隔（分钟）")
    parser.add_argument("--max-interval", type=float, help="最大间隔（分钟）")
    parser.add_argument("--daily-limit", type=int, help="每日上限")
    args = parser.parse_args()

    cfg = load_env()
    min_iv = args.min_interval if args.min_interval is not None else parse_float(cfg, "HME_MIN_INTERVAL_MIN", 10)
    max_iv = args.max_interval if args.max_interval is not None else parse_float(cfg, "HME_MAX_INTERVAL_MIN", 15)
    limit = args.daily_limit if args.daily_limit is not None else int(cfg.get("HME_DAILY_LIMIT", "20"))
    if min_iv <= 0 or max_iv < min_iv:
        raise SystemExit("间隔参数无效: 需要 0 < min <= max")
    if limit < 1:
        raise SystemExit("每日上限必须 >= 1")

    state = normalize_state(load_state())
    if args.status:
        print(f"日期: {state['date']}  今日已创建: {state['count']}/{limit}")
        for item in state.get("created", []):
            print(f"  - {item.get('at')}  {item.get('email')}")
        return

    username = cfg.get("HME_USERNAME", "")
    password = cfg.get("HME_PASSWORD", "")
    if not username or not password:
        raise SystemExit(f"请先在 {ENV_FILE} 填写 HME_USERNAME / HME_PASSWORD（Web UI 的管理员账号）")

    client = Client(cfg["HME_BASE_URL"])
    client.login(username, password)
    account = pick_account(client.accounts(), cfg.get("HME_ACCOUNT_ID", "").strip())
    account_id = account["id"]

    if args.check:
        print(f"连接: {cfg['HME_BASE_URL']}")
        print(f"账号: {account.get('name')}  id={account_id}")
        print(f"iCloud 邮箱: {account.get('icloud_email') or account.get('real_email') or '(未设置)'}")
        print(f"IMAP: {'已配置' if account.get('app_password') else '未配置（请在 Web UI 设置 App 专用密码）'}")
        print(f"别名总数: {account.get('alias_total', 0)}")
        print(f"今日: {state['count']}/{limit}")
        print("检查通过")
        return

    def next_interval_wait():
        last = state.get("last_created_at")
        if not last:
            return 0.0
        try:
            last_dt = dt.datetime.fromisoformat(last)
        except ValueError:
            return 0.0
        target = last_dt + dt.timedelta(minutes=random.uniform(min_iv, max_iv))
        return max(0.0, (target - dt.datetime.now()).total_seconds())

    def create_one():
        n = state["count"] + 1
        label = f"{cfg.get('HME_LABEL_PREFIX', 'auto')} {today()} #{n}"
        code, body = client.create_alias(account_id, label)
        if code == 401:
            log("会话失效，重新登录后重试")
            client.login(username, password)
            code, body = client.create_alias(account_id, label)
        if code != 200 or not body.get("success"):
            raise ApiError(f"创建失败: {body.get('message') or code}")
        data = body.get("data") or {}
        at = dt.datetime.now().isoformat(timespec="seconds")
        email = data.get("email", "")
        state["count"] = n
        state["last_created_at"] = at
        state["created"].insert(0, {"at": at, "email": email, "label": data.get("label", label)})
        save_state(state)
        log(f"创建成功 ({n}/{limit}): {email}")
        return email

    if args.once:
        if state["count"] >= limit:
            log(f"今日已达上限 {limit}，未创建")
            return
        create_one()
        return

    if args.dry_run:
        wait_sec = next_interval_wait()
        next_at = dt.datetime.now() + dt.timedelta(seconds=wait_sec)
        print(f"账号: {account.get('name')} ({account_id})")
        print(f"今日: {state['count']}/{limit}，剩余 {max(0, limit - state['count'])}")
        print(f"间隔: {min_iv:g}–{max_iv:g} 分钟")
        print(f"下一次创建: {next_at.strftime('%H:%M:%S') if wait_sec else '立即'}")
        return

    log(f"调度器启动: 账号={account.get('name')} 间隔={min_iv:g}-{max_iv:g} 分钟 每日上限={limit}")
    try:
        while True:
            state = normalize_state(state)
            if state["count"] >= limit:
                now = dt.datetime.now()
                tomorrow = dt.datetime.combine(now.date() + dt.timedelta(days=1), dt.time(0, 5))
                wait_sec = (tomorrow - now).total_seconds() + random.uniform(0, 300)
                log(f"今日已达上限 {limit}，休眠到 {tomorrow.strftime('%Y-%m-%d %H:%M')} 后继续")
                time.sleep(max(60, wait_sec))
                state = normalize_state(state)
                continue
            wait_sec = next_interval_wait()
            if wait_sec > 0:
                log(f"等待 {wait_sec / 60:.1f} 分钟后创建下一个")
                time.sleep(wait_sec)
                continue
            try:
                create_one()
            except ApiError as exc:
                log(f"{exc}；5 分钟后重试")
                time.sleep(300)
    except KeyboardInterrupt:
        log("已停止")


if __name__ == "__main__":
    main()
