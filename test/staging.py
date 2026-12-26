#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""End-to-end check of staging copies. Run on the server:
   python3 staging.py panel.test owner <password>"""
import os, pwd, sys
src = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "e2e.py")).read()
exec(src.split('P = "customer')[0])  # the same helpers
P = "customer-password-1"
def sh(*c, **k): return subprocess.run(c, capture_output=True, text=True, **k)
a = S(ADMIN, PW)
a("POST", "/api/plans", {"name": "Staging", "mem_mb": 1024, "cpu_pct": 200, "max_sites": 7, "max_mailboxes": 2, "max_databases": 9, "disk_mb": 0, "mail_mb": 0, "terminal": True, "web_conf": True, "mail_hour": 50, "mail_day": 500})
plan = [p for p in a("GET", "/api/plans")[1] if p["name"] == "Staging"][0]["id"]
def acc(u): return a("POST", "/api/accounts", {"username": u, "password": P, "role": "customer", "email": u + "@example.net", "plan_id": plan})[1]["id"]
sam, eve = acc("samuel"), acc("evelyn")
B, E = S("samuel", P), S("evelyn", P)
def info(): return a("GET", f"/api/accounts/{sam}")[1]
def site(i): return [s for s in info()["sites"] if s["id"] == i][0]
def path(i, p): return f"/srv/panel/samuel/{i}/{p}"
def put(i, p, text):
    f = path(i, p); os.makedirs(os.path.dirname(f), exist_ok=True); open(f, "w").write(text); u = pwd.getpwnam("samuel"); os.chown(f, u.pw_uid, u.pw_gid); os.chown(os.path.dirname(f), u.pw_uid, u.pw_gid)
def sql(db, q): return sh("mariadb", "-N", "-B", db, "-e", q).stdout.strip()
def until(f, secs=20):
    for _ in range(secs * 2):
        r = f()
        if r: return r
        time.sleep(.5)
    return f()
port = WEBPORT

# WordPress, with addresses in every form a plugin saves them
c, w = B("POST", f"/api/accounts/{sam}/sites", {"domain": "sam.com", "kind": "wordpress", "title": "Sam"}); ok("WordPress website", c == 200, w); live = w["id"]; ldb = f"samuel_wp{live}"
ser = 'a:2:{s:1:"u";s:%d:"http://sam.com%s/x";s:1:"n";i:5;}' % (len(f"http://sam.com{port}/x"), port)
js = r'{"u":"https:\/\/www.sam.com\/p"}'; other = "http://sam.com.eg/ and //notsam.com and me@sam.com"
sql(ldb, "insert into wp_options(option_name,option_value) values('t_ser','%s'),('t_json','%s'),('t_other','%s')" % (ser, js.replace("\\", "\\\\"), other))
put(live, "public/wp-content/uploads/pic.txt", "picture"); put(live, "public/wp-content/themes/mine.txt", "one")
os.symlink("/etc/passwd", path(live, "public/link")); os.symlink(f"/srv/panel/evelyn", path(live, "public/link2"))
c, r = B("POST", f"/api/sites/{live}/copy", {"domain": "staging.sam.com"}); ok("staging copy", c == 200 and r["left"] == [], r); st = r["id"]; sdb = f"samuel_st{st}"
s = site(st); ok("it is on and knows its live website", not s["off"] and s["staging_of"] == live, s)
ok("it has its own database", int(sql(sdb, "select count(*) from wp_options") or 0) > 50 and [d["copied"] for d in info()["databases"] if d["name"] == sdb] == [True])
ok("its address", sql(sdb, "select option_value from wp_options where option_name='siteurl'") == f"http://staging.sam.com{port}", sql(sdb, "select option_value from wp_options where option_name='siteurl'"))
v = sql(sdb, "select option_value from wp_options where option_name='t_ser'"); ok("saved lists still count right", v == ser.replace("sam.com", "staging.sam.com").replace(f"s:{len(f'http://sam.com{port}/x')}:", f"s:{len(f'http://staging.sam.com{port}/x')}:"), v)
v = sql(sdb, "select option_value from wp_options where option_name='t_json'"); ok("addresses inside JSON", "staging.sam.com" in v and "www" not in v and "https" not in v, v)
v = sql(sdb, "select option_value from wp_options where option_name='t_other'"); ok("other names stay", v == "http://sam.com.eg/ and //notsam.com and me@sam.com", v)
until(lambda: web("staging.sam.com", "/")[0] == 200); h = sh("curl", "-si", "-H", f"Host: staging.sam.com{port}", "http://127.0.0.1/").stdout
ok("the copy works", " 200 " in h.split("\n")[0] and "staging.sam.com" in h, h[:300]); ok("search engines stay away", "x-robots-tag: noindex" in h.lower())
h = sh("curl", "-si", "-H", f"Host: sam.com{port}", "http://127.0.0.1/").stdout; ok("the live website is as before", " 200 " in h.split("\n")[0] and "staging" not in h and "noindex" not in h.split("\r\n\r\n")[0].lower(), h[:300])
cfg = open(path(st, "public/wp-config.php")).read(); ok("its settings name only its own database", sdb in cfg and ldb not in cfg)
ok("links are copied as links", os.path.islink(path(st, "public/link")) and os.path.islink(path(st, "public/link2")))
ok("a copy of a copy is refused", B("POST", f"/api/sites/{st}/copy", {"domain": "x.sam.com"})[0] == 400); ok("the same address twice is refused", B("POST", f"/api/sites/{live}/copy", {"domain": "staging.sam.com"})[0] != 200)
ok("a stranger cannot copy it", E("POST", f"/api/sites/{live}/copy", {"domain": "eve.com"})[0] in (403, 404) and E("POST", f"/api/sites/{st}/live", {"database": True})[0] in (403, 404)); ok("the live website cannot be put live", B("POST", f"/api/sites/{live}/live", {"database": False})[0] == 400)

# changes on both sides, then files only
put(st, "public/wp-content/themes/mine.txt", "two"); put(live, "public/wp-content/uploads/2026/late.txt", "late"); sql(sdb, "update wp_options set option_value='Sam 2' where option_name='blogname'"); sql(ldb, "insert into wp_options(option_name,option_value) values('t_order','new')")
c, r = B("POST", f"/api/sites/{st}/live", {"database": False}); ok("files only go live", c == 200, r)
ok("the new file is live", open(path(live, "public/wp-content/themes/mine.txt")).read() == "two"); ok("late uploads stay", open(path(live, "public/wp-content/uploads/2026/late.txt")).read() == "late")
ok("the live data is untouched", sql(ldb, "select option_value from wp_options where option_name='blogname'") == "Sam" and sql(ldb, "select option_value from wp_options where option_name='t_order'") == "new"); ok("the live settings are its own", ldb in open(path(live, "public/wp-config.php")).read())
until(lambda: web("sam.com", "/")[0] == 200); ok("the live website works", web("sam.com", "/")[0] == 200)
# with the data
c, r = B("POST", f"/api/sites/{st}/live", {"database": True}); ok("files and data go live", c == 200, r)
ok("the data is live, at the live address", sql(ldb, "select option_value from wp_options where option_name='blogname'") == "Sam 2" and sql(ldb, "select option_value from wp_options where option_name='siteurl'") == f"http://sam.com{port}" and sql(ldb, "select option_value from wp_options where option_name='t_order'") == "")
ok("no staging address is left", sql(ldb, "select count(*) from wp_options where option_value like '%staging.sam.com%'") == "0"); h = sh("curl", "-si", "-H", f"Host: sam.com{port}", "http://127.0.0.1/").stdout; ok("the live website works with it", " 200 " in h.split("\n")[0] and "Sam 2" in h and "staging" not in h, h[:300])
bs = B("GET", f"/api/accounts/{sam}/backups")[1]["backups"]; ok("both times a backup was made first", len([b for b in bs if b["kind"] == "safety" and not b["error"]]) == 2, bs)
c, r = B("POST", f"/api/backups/{bs[0]['id']}/restore", {"what": "database", "name": ldb}); ok("and it brings the old data back", c == 200 and sql(ldb, "select option_value from wp_options where option_name='blogname'") == "Sam", r)

# a PHP website whose settings the panel can change, and one it cannot
c, p = B("POST", f"/api/accounts/{sam}/sites", {"domain": "app.net", "kind": "php"}); pid = p["id"]
c, d = B("POST", f"/api/accounts/{sam}/databases", {"name": "app", "kind": "postgres", "site_id": pid}); c, m = B("POST", f"/api/accounts/{sam}/databases", {"name": "appmy", "kind": "mysql", "site_id": pid})
put(pid, ".env", f"APP_URL=http://app.net\nDATABASE_URL=\"postgres://{d['username']}:{d['password']}@localhost:5433/{d['name']}?host=/run/postgresql\"\nDB_NAME={m['name']}\nDB_USER={m['username']}\nDB_PASSWORD={m['password']}\nOTHER_PASSWORD=keep\n")
put(pid, "public/index.php", "<?php foreach (file('/site/.env') as $l) { [$k,$v]=explode('=',trim($l),2); $e[$k]=trim($v,'\"'); } $u=parse_url($e['DATABASE_URL']); $p=new PDO('pgsql:host=/run/postgresql;port=5433;dbname='.trim($u['path'],'/'),$u['user'],$u['pass']); $m=new PDO('mysql:host=localhost;dbname='.$e['DB_NAME'],$e['DB_USER'],$e['DB_PASSWORD']); $p->exec('create table if not exists t(a int)'); $m->exec('create table if not exists t(a int)'); if(isset($_GET['add'])){ $p->exec('insert into t values(1)'); $m->exec('insert into t values(1)'); } echo $p->query('select count(*) from t')->fetchColumn(),$m->query('select count(*) from t')->fetchColumn();")
until(lambda: web("app.net", "/")[0] == 200); web("app.net", "/?add"); ok("a website with two databases", web("app.net", "/")[1] == "11", web("app.net", "/"))
c, r = B("POST", f"/api/sites/{pid}/copy", {"domain": "try.net"}); ok("copy with two databases", c == 200 and r["left"] == [], r); t = r["id"]; env = open(path(t, ".env")).read()
ok("other settings stay", "OTHER_PASSWORD=keep" in env and "APP_URL=http://try.net" in env, env.split("DATABASE")[0]); until(lambda: web("try.net", "/")[0] == 200); web("try.net", "/?add"); ok("each writes to its own data", (web("try.net", "/")[1], web("app.net", "/")[1]) == ("22", "11"), (web("try.net", "/"), web("app.net", "/")))
c, r = B("POST", f"/api/sites/{t}/live", {"database": True}); until(lambda: web("app.net", "/")[0] == 200); ok("two databases go live", c == 200 and web("app.net", "/")[1] == "22", (r, web("app.net", "/")))
put(t, "public/inc/settings.php", f"<?php $db = 'samuel_st{t}';"); c, r = B("POST", f"/api/sites/{t}/live", {"database": False}); ok("staging settings never go live", c != 200 and "settings.php" in str(r) and not os.path.exists(path(pid, "public/inc/settings.php")), r)
put(pid, "public/inc/conf.php", f"<?php $db = '{m['name']}';"); c, r = B("POST", f"/api/sites/{pid}/copy", {"domain": "two.net"}); ok("a copy that names the live database stays off", c == 200 and r["left"] == ["public/inc/conf.php"] and site(r["id"])["off"], r)
n = len(info()["databases"]); c, x = B("DELETE", f"/api/sites/{r['id']}?confirm=two.net"); ok("deleting a copy deletes its databases only", c == 200 and len(info()["databases"]) == n - 2 and web("app.net", "/")[1] == "22", x)
ok("a full package refuses more copies", [B("POST", f"/api/accounts/{sam}/sites", {"domain": f"s{i}.net", "kind": "static"})[0] for i in range(3)] == [200] * 3 and B("POST", f"/api/sites/{pid}/copy", {"domain": "no.net"})[0] == 400)
ok("nothing is left behind", not [f for f in os.listdir("/srv/panel/samuel") if f.startswith(".restore")])
print("\n%s" % ("ALL PASSED" if not fails else f"{fails} FAILED")); sys.exit(bool(fails))
