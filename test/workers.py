#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""End-to-end check of background workers and the Redis-type cache. Run on the
server: python3 workers.py panel.test owner <password>"""
import os, pwd, sys
src = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "e2e.py")).read()
exec(src.split('P = "customer')[0])  # the same helpers
P = "customer-password-1"
def sh(*c, **k): return subprocess.run(c, capture_output=True, text=True, **k)
def until(f, secs=40):
    for _ in range(secs * 2):
        r = f()
        if r: return r
        time.sleep(.5)
    return f()
a = S(ADMIN, PW)
a("POST", "/api/plans", {"name": "Workers", "mem_mb": 1024, "cpu_pct": 200, "max_sites": 9, "max_mailboxes": 2, "max_databases": 9, "disk_mb": 0, "mail_mb": 0, "terminal": True, "web_conf": True, "mail_hour": 50, "mail_day": 500})
plan = [p for p in a("GET", "/api/plans")[1] if p["name"] == "Workers"][0]["id"]
def acc(u): return a("POST", "/api/accounts", {"username": u, "password": P, "role": "customer", "email": u + "@example.net", "plan_id": plan})[1]["id"]
dana, ivan = acc("dana"), acc("ivan"); B, E = S("dana", P), S("ivan", P)
def path(i, p): return f"/srv/panel/dana/{i}/{p}"
def put(i, p, text): f = path(i, p); open(f, "w").write(text); u = pwd.getpwnam("dana"); os.chown(f, u.pw_uid, u.pw_gid)
def site(i): return [s for s in a("GET", f"/api/accounts/{dana}")[1]["sites"] if s["id"] == i][0]
def ws(): return B("GET", f"/api/accounts/{dana}/workers")[1]
def units(i): return sorted(f[len(f"panel-dana-{i}"):-10] for f in os.listdir("/etc/containers/systemd") if f.startswith(f"panel-dana-{i}") and f.endswith(".container"))
def active(u): return sh("systemctl", "is-active", u).stdout.strip() == "active"
def vk(i, *c): return sh("podman", "exec", f"panel-dana-{i}-cache", "valkey-cli", *c).stdout.strip()

c, r = B("POST", f"/api/accounts/{dana}/sites", {"domain": "dana.com", "kind": "node"}); i = r["id"]; ok("Node.js website", c == 200, r)
put(i, "worker.js", 'const net = require("net"), fs = require("fs"); let n = 0; console.log("worker says hello " + process.env.REDIS_HOST); fs.appendFileSync("starts.txt", "x"); setInterval(() => fs.writeFileSync("tick.txt", String(++n)), 200); process.on("SIGTERM", () => { fs.writeFileSync("bye.txt", "1"); process.exit(0) })')
c, r = B("POST", f"/api/sites/{i}/workers", {"name": "Queue", "command": "exec node worker.js", "enabled": True}); ok("a worker is added", c == 200, r)
ok("it runs", until(lambda: os.path.exists(path(i, "tick.txt"))) and until(lambda: ws()[0]["state"] == "running"), ws()); w = ws()[0]["id"]
ok("its logs", until(lambda: "worker says hello" in B("GET", f"/api/workers/{w}/logs")[1]["logs"], 10)); unit = f"panel-dana-{i}-w{w}"
ok("it runs as the customer, in the customer's limits", sh("ps", "-o", "user=", "-p", sh("podman", "inspect", "-f", "{{.State.Pid}}", unit).stdout.strip()).stdout.strip().startswith("dana") and "panel-dana.slice" in sh("systemctl", "show", unit, "-p", "Slice").stdout)
ok("a stranger cannot touch it", all(x in (403, 404) for x in (E("GET", f"/api/workers/{w}/logs")[0], E("POST", f"/api/workers/{w}/restart")[0], E("DELETE", f"/api/workers/{w}")[0], E("POST", f"/api/sites/{i}/workers", {"name": "x", "command": "id", "enabled": True})[0], E("GET", f"/api/accounts/{dana}/workers")[0], E("POST", f"/api/sites/{i}/redis", {"on": True})[0])))
n = len(open(path(i, "starts.txt")).read()); sh("podman", "kill", unit); ok("a killed worker starts again", until(lambda: len(open(path(i, "starts.txt")).read()) > n))
until(lambda: active(unit + ".service")); time.sleep(1); n = len(open(path(i, "starts.txt")).read()); B("POST", f"/api/sites/{i}/restart"); ok("restarting the website restarts it, gently", until(lambda: len(open(path(i, "starts.txt")).read()) > n) and os.path.exists(path(i, "bye.txt")))
c, r = B("POST", f"/api/sites/{i}/workers", {"name": "Broken", "command": "echo 'it broke: %n \"$HOME\"'; exit 1", "enabled": True}); b = [x for x in ws() if x["name"] == "Broken"][0]["id"]
ok("a worker that ends is shown", until(lambda: [x["state"] for x in ws() if x["id"] == b] == ["crashing"] and 'it broke: %n "$HOME"' in B("GET", f"/api/workers/{b}/logs")[1]["logs"]), (ws(), B("GET", f"/api/workers/{b}/logs"))); ok("and the website still works", web("dana.com")[0] == 200)
ok("delete it", B("DELETE", f"/api/workers/{b}")[0] == 200 and units(i) == ["", f"-w{w}"], units(i))
B("POST", f"/api/sites/{i}/power", {"on": False}); ok("turning the website off stops it", units(i) == [] and not active(unit + ".service")); B("POST", f"/api/sites/{i}/power", {"on": True}); ok("and on starts it", until(lambda: active(unit + ".service")))
B("POST", f"/api/sites/{i}/workers", {"id": w, "name": "Queue", "command": "exec node worker.js", "enabled": False}); ok("a worker can be off", ws()[0]["state"] == "off" and units(i) == [""]); B("POST", f"/api/sites/{i}/workers", {"id": w, "name": "Queue", "command": "exec node worker.js", "enabled": True})
for k in range(5): c = B("POST", f"/api/sites/{i}/workers", {"name": f"n{k}", "command": "sleep 9", "enabled": False})[0]
ok("at most five", c == 400 and len(ws()) == 5)

# the cache
c, r = B("POST", f"/api/sites/{i}/redis", {"on": True}); ok("cache on", c == 200 and r["host"] == f"panel-dana-{i}-cache", r); ok("it answers", until(lambda: vk(i, "ping") == "PONG"))
put(i, "server.js", 'const net = require("net"); require("http").createServer((q, r) => { const c = net.connect(process.env.REDIS_PORT, process.env.REDIS_HOST, () => c.write("INCR hits\\r\\n")); c.on("error", (e) => r.end("no " + e.code)); c.once("data", (d) => { r.end("hit" + d); c.end() }) }).listen(process.env.PORT)')
ok("many restarts in a row do not stop it", all([B("POST", f"/api/sites/{i}/restart")[0] == 200 for _ in range(7)]))
ok("the website reaches it", until(lambda: web("dana.com")[1].startswith("hit:")), web("dana.com")); web("dana.com"); v = int(vk(i, "get", "hits"))
B("POST", f"/api/sites/{i}/restart"); ok("a restart keeps what is in it", until(lambda: int(vk(i, "get", "hits") or 0) >= v), vk(i, "get", "hits")); ok("it is full at 64 MB", vk(i, "config", "get", "maxmemory").endswith("67108864"))
c, r = E("POST", f"/api/accounts/{ivan}/sites", {"domain": "ivan.com", "kind": "node"}); j = r["id"]; ip = sh("podman", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", f"panel-dana-{i}-cache").stdout.strip()
o = sh("podman", "exec", f"panel-ivan-{j}", "node", "-e", f'const c=require("net").connect({{host:"{ip}",port:6379,timeout:3000}},()=>{{console.log("REACHED");process.exit()}});c.on("error",e=>{{console.log(e.code);process.exit()}});c.on("timeout",()=>{{console.log("TIMEOUT");process.exit()}})'); ok("another customer cannot reach it", o.stdout.strip() and "REACHED" not in o.stdout, o)
B("POST", f"/api/sites/{i}/redis", {"on": False}); ok("cache off", units(i) == ["", f"-w{w}"] and not os.path.exists(f"/srv/panel/dana/.cache-{i}"), units(i))

# WordPress
c, r = B("POST", f"/api/accounts/{dana}/sites", {"domain": "wp-dana.com", "kind": "wordpress", "title": "Dana"}); p = r["id"]; login = r["wordpress"]; db = f"dana_wp{p}"
c, r = B("POST", f"/api/sites/{p}/redis", {"on": True}); ok("WordPress cache on", c == 200, r); until(lambda: vk(p, "ping") == "PONG"); st, t = web("wp-dana.com"); web("wp-dana.com")
ok("WordPress uses it", st == 200 and int(vk(p, "dbsize") or 0) > 10, (st, vk(p, "dbsize"), sh("journalctl", "-u", f"panel-dana-{p}", "-n", "14", "--no-pager", "-o", "cat").stdout[-480:])); ok("its plugin is on", "redis-cache" in sh("mariadb", "-NB", db, "-e", "select option_value from wp_options where option_name='active_plugins'").stdout)
c, r = B("POST", f"/api/sites/{p}/copy", {"domain": "staging.wp-dana.com"}); q = r["id"]; until(lambda: vk(q, "ping") == "PONG"); st, t = web("staging.wp-dana.com"); ok("a staging copy has its own cache", st == 200 and int(vk(q, "dbsize") or 0) > 10 and "staging.wp-dana.com" in t and "staging" not in web("wp-dana.com")[1], (st, vk(q, "dbsize")))
sh("mariadb", db, "-e", "update wp_options set option_value='Changed' where option_name='blogname'"); sh("podman", "stop", f"panel-dana-{p}-cache"); ok("without the cache WordPress still works", web("wp-dana.com")[0] == 200)
until(lambda: vk(p, "ping") == "PONG"); c, r = B("POST", f"/api/sites/{p}/redis", {"on": False}); ok("WordPress cache off", c == 200 and web("wp-dana.com")[0] == 200 and not os.path.exists(path(p, "public/wp-content/object-cache.php")) and "-cache" not in units(p), (r, units(p)))
B("DELETE", f"/api/sites/{i}?confirm=dana.com"); ok("deleting the website removes all of it", units(i) == [] and not [f for f in os.listdir("/var/lib/panel-agent/workers") if f.startswith(f"{i}-")])
print("\n%s" % ("ALL PASSED" if not fails else f"{fails} FAILED")); sys.exit(bool(fails))
