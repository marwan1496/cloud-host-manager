#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""End-to-end check of bringing an account over from cPanel. Run on the server:
   python3 cpanel.py panel.test owner <password>
The backup is made here, in the layout that cPanel documents. It is not from a
real cPanel server."""
import io, os, pwd, ssl, sys, tarfile
src = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "e2e.py")).read()
exec(src.split('P = "customer')[0])  # the same helpers
P = "customer-password-1"
def sh(*c, **k): return subprocess.run(c, capture_output=True, text=True, **k)
def until(f, secs=60):
    for _ in range(secs * 2):
        r = f()
        if r: return r
        time.sleep(.5)
    return f()
a = S(ADMIN, PW)
a("POST", "/api/plans", {"name": "Import", "mem_mb": 1024, "cpu_pct": 200, "max_sites": 4, "max_mailboxes": 9, "max_databases": 9, "disk_mb": 0, "mail_mb": 0, "terminal": True, "web_conf": True, "mail_hour": 50, "mail_day": 500})
plan = [p for p in a("GET", "/api/plans")[1] if p["name"] == "Import"][0]["id"]
def acc(u): return a("POST", "/api/accounts", {"username": u, "password": P, "role": "customer", "email": u + "@example.net", "plan_id": plan})[1]["id"]
old, nora = acc("oldone"), acc("nora"); N = S("nora", P)
def info(): return a("GET", f"/api/accounts/{nora}")[1]
def path(i, p): return f"/srv/panel/nora/{i}/{p}"

# a real WordPress, packed the way cPanel does it
c, w = a("POST", f"/api/accounts/{old}/sites", {"domain": "nora.com", "kind": "wordpress", "title": "Nora writes"}); ok("a WordPress to pack", c == 200, w); wid = w["id"]; pub = f"/srv/panel/oldone/{wid}/public"
ok("it is installed", until(lambda: os.path.exists(pub + "/wp-config.php") and web("nora.com")[0] == 200 and "Nora writes" in web("nora.com")[1], 90), web("nora.com")[0])
sql = sh("mariadb-dump", "--single-transaction", f"oldone_wp{wid}").stdout
sql = "SET @@GLOBAL.GTID_PURGED=/*!80000 '+'*/ 'aaaa-1:1-5,\nbbbb-2:1-7';\nSET @@SESSION.SQL_LOG_BIN= 0;\n" + sql + """
CREATE TABLE eight (a varchar(20)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_0900_ai_ci;
INSERT INTO eight VALUES ('from eight');
/*!50013 DEFINER=`noraold`@`localhost` SQL SECURITY DEFINER */
"""
sql = sql.replace("/*!50013 DEFINER=`noraold`@`localhost` SQL SECURITY DEFINER */\n", "/*!50001 CREATE ALGORITHM=UNDEFINED */\n/*!50013 DEFINER=`noraold`@`localhost` SQL SECURITY DEFINER */\n/*!50001 VIEW v AS select a from eight */;\n")
hash6 = sh("openssl", "passwd", "-6", "-salt", "abcdefgh", "old-mail-password").stdout.strip()
buf = f"/var/lib/panel-import/cpmove-noraold.tar.gz"; os.makedirs("/var/lib/panel-import", mode=0o700, exist_ok=True)
t = tarfile.open(buf, "w:gz", compresslevel=1); top = "cpmove-noraold/"
def put(n, body, mode=0o644): h = tarfile.TarInfo(top + n); b = body if isinstance(body, bytes) else body.encode(); h.size = len(b); h.mode = mode; h.mtime = 1700000000; t.addfile(h, io.BytesIO(b))
def link(n, to, kind=tarfile.SYMTYPE, raw=False): h = tarfile.TarInfo(n if raw else top + n); h.type = kind; h.linkname = to; t.addfile(h)
put("cp/noraold", "DNS=nora.com\nPLAN=basic\n"); put("homedir_paths", "/home/noraold\n"); put("version", "archive version: 4\n")
wpc = open(pub + "/wp-config.php").read()
for r, ds, fs in os.walk(pub):
    for f in fs:
        p = os.path.join(r, f); n = os.path.relpath(p, pub)
        if n != "wp-config.php" and not n.startswith("wp-content/languages"): put("homedir/public_html/" + n, open(p, "rb").read())
import re
for k, v in (("DB_NAME", "noraold_wp1"), ("DB_USER", "noraold_wpu"), ("DB_PASSWORD", "old$pass'\\\\x"[:8]), ("DB_HOST", "127.0.0.1")): wpc = re.sub(rf"define\('{k}', '[^']*'\)", lambda m: f"define( '{k}', '{v}' )", wpc)
put("homedir/public_html/wp-config.php", wpc)
put("homedir/public_html/.htaccess", "# mine\n# php -- BEGIN cPanel-generated handler, do not edit\n<IfModule mime_module>\n  AddHandler application/x-httpd-ea-php81 .php\n</IfModule>\n# php -- END cPanel-generated handler, do not edit\n# end\n")
put("homedir/public_html/shop.net/index.php", "<?php $c = new mysqli('localhost', 'noraold_shop', 'secret', 'noraold_shop'); echo 'shop';"); put("homedir/public_html/shop.net/.env", "DB_DATABASE=noraold_shop\nDB_USERNAME=noraold_shopu\nDB_PASSWORD=secret\n")
put("homedir/blog/index.php", "<?php echo 'blog on ' . PHP_MAJOR_VERSION;"); put("homedir/apps/x.txt", "x")
link("homedir/public_html/evil", "/etc/passwd"); link("homedir/public_html/hard", top + "homedir/blog/index.php", tarfile.LNKTYPE); link("homedir/public_html/dirlink", "/etc")
for n in ("cpmove-noraold/../../../../tmp/planted", "/tmp/planted2", "cpmove-noraold/homedir/public_html/../../../../../../tmp/planted3"): h = tarfile.TarInfo(n); h.size = 1; t.addfile(h, io.BytesIO(b"x"))
h = tarfile.TarInfo(top + "homedir/public_html/dev"); h.type = tarfile.CHRTYPE; h.devmajor, h.devminor = 1, 3; t.addfile(h)
put("mysql/noraold_wp1.sql", sql); put("mysql/noraold_wp1.create", "CREATE DATABASE x;"); put("mysql/noraold_shop.sql", "create table s(a int); insert into s values (7);")
put("mysql/noraold_bad.sql", "use mysql; create table x(a int); select * from mysql.global_priv;")
put("mysql.sql", "GRANT USAGE ON *.* TO 'noraold'@'localhost' IDENTIFIED BY PASSWORD '*X';\nGRANT ALL PRIVILEGES ON `noraold\\_wp1`.* TO 'noraold_wpu'@'localhost';\n")
put("userdata/main", "---\naddon_domains:\n  shop.net: shop.nora.com\nmain_domain: nora.com\nparked_domains:\n  - nora.org\nsub_domains:\n  - blog.nora.com\n  - shop.nora.com\n")
for f, d, php in (("nora.com", "public_html", "ea-php84"), ("shop.nora.com", "public_html/shop.net", "ea-php56"), ("blog.nora.com", "blog", "inherit")): put("userdata/" + f, f"---\ndocumentroot: /home/noraold/{d}\nhomedir: /home/noraold\nphpversion: {php}\nservername: {f}\n")
put("dnszones/nora.com.db", "$TTL 14400\nnora.com. 14400 IN MX 0 nora.com.\nnora.com. 14400 IN MX 10 aspmx.l.google.com.\nnora.com. 14400 IN TXT \"google-site-verification=abc\"\nwww 14400 IN CNAME nora.com.\nstatus 300 IN CNAME stats.example.org.\n")
put("cron/noraold", "SHELL=/bin/bash\n*/5 * * * * php /home/noraold/public_html/wp-cron.php\n"); put("va/nora.com", "sales@nora.com: someone@example.org\n*: \":fail: No Such User Here\"\n")
put("homedir/etc/nora.com/shadow", f"anna:{hash6}:19000::::::\nbert:$1$abcdefgh$xxxxxxxxxxxxxxxxxxxxxx:19000::::::\n"); put("homedir/etc/nora.com/quota", "anna:524288000\n")
msg = lambda n: f"From: x@example.org\r\nTo: anna@nora.com\r\nSubject: Old message {n}\r\n\r\nHello {n}\r\n"
size = str(len(msg(1)))
put("homedir/mail/nora.com/anna/cur/1700000001.M1P1.host,S=" + size + ":2,S", msg(1)); put("homedir/mail/nora.com/anna/new/1700000002.M2P1.host,S=" + size + "", msg(2)); put("homedir/mail/nora.com/anna/.Sent/cur/1700000003.M3P1.host,S=" + size + ":2,S", msg(3)); put("homedir/mail/nora.com/anna/.Work.Old/cur/1700000005.M5P1.host,S=" + size + ":2,S", msg(5)); put("homedir/mail/cur/1700000004.M4P1.host", "system")
put("homedir/mail/nora.com/anna/subscriptions", "x"); link("homedir/mail/nora.com/anna/cur/1700000009.link", "/etc/shadow")
t.close(); a("DELETE", f"/api/accounts/{old}?confirm=oldone")

U = f"/api/accounts/{nora}/import"
def I(): return a("GET", U)[1]["import"]
ok("a customer cannot import", N("GET", U)[0] == 403 and N("PUT", U + "?file=cpmove-noraold.tar.gz")[0] == 403)
ok("names outside the folder are refused", all(a("PUT", U + "?file=" + x)[0] == 400 for x in ("../../etc/passwd.tar.gz", "%2Fetc%2Fshadow", "..tar.gz", "a%20b.tar.gz")))
ok("the file on the server is listed", "cpmove-noraold.tar.gz" in [f["name"] for f in a("GET", U)[1]["server"]["files"]])
def upload(body):
    x = http.client.HTTPSConnection(HOST, 8443, context=CTX, timeout=300); x.request("PUT", U, body, {"X-Panel": "1", "Cookie": a.cookie, "Content-Type": "application/octet-stream"}); r = x.getresponse(); return r.status, r.read()
c, r = upload(b"this is not a backup" * 1000); until(lambda: I()["state"] == "failed"); ok("a wrong file is explained", c == 200 and "damaged" in I()["error"], I())
c, r = upload(open(buf, "rb").read()); ok("upload", c == 200, r); until(lambda: I()["state"] != "reading"); f = I()["found"]
ok("the websites are found", [(s["domain"], s["root"], s["kind"], s["php"]) for s in f["sites"]] == [("nora.com", "public_html", "wordpress", "8.4"), ("blog.nora.com", "blog", "php", ""), ("shop.net", "public_html/shop.net", "php", "5.6")], f["sites"])
ok("databases and mailboxes too", [d["name"] for d in f["dbs"]] == ["noraold_bad", "noraold_shop", "noraold_wp1"] and [(b["address"], b["messages"], b.get("hash")) for b in f["boxes"]] == [("anna@nora.com", 4, "kept"), ("bert@nora.com", 0, None)], (f["dbs"], f["boxes"]))
n = json.dumps(f["notes"]); ok("what is left out is listed", all(x in n for x in ("nora.org", "wp-cron.php", "sales@nora.com", "aspmx.l.google.com", "stats.example.org", "google-site", "apps (")) and "www" not in n and "shop.nora.com" not in n, f["notes"])
c, r = a("POST", U, {"sites": [s["domain"] for s in f["sites"]], "dbs": [d["name"] for d in f["dbs"]], "boxes": [b["address"] for b in f["boxes"]]}); ok("import starts", c == 200, r); ok("only one at a time", a("POST", U, {"sites": ["nora.com"], "dbs": [], "boxes": []})[0] == 400)
until(lambda: I()["state"] in ("done", "failed"), 200); i = I(); rep = {x["name"]: x for x in i["report"]}
ok("everything but the bad database came over", i["state"] == "done" and [x["name"] for x in i["report"] if not x["ok"]] == ["noraold_bad"] and "loaded: ERROR" in rep["noraold_bad"]["text"], i["report"])
d = {x["name"]: x for x in info()["databases"]}; s = {x["domain"]: x for x in info()["sites"]}; ok("the databases have new names", sorted(d) == ["nora_shop", "nora_wp1"], d); ok("each belongs to its website", d["nora_wp1"]["site_id"] == s["nora.com"]["id"] and d["nora_shop"]["site_id"] == s["shop.net"]["id"], d)
sh("mariadb", "nora_wp1", "-e", f"update wp_options set option_value='http://nora.com{WEBPORT}' where option_name in ('siteurl','home')"); until(lambda: web("nora.com")[0] == 200); st, b = web("nora.com"); ok("WordPress works", st == 200 and "Nora writes" in b, (st, b[:300]))
ok("a view and MySQL 8 text came too", sh("mariadb", "-NB", "nora_wp1", "-e", "select a from v").stdout.strip() == "from eight"); nid = s["nora.com"]["id"]
ok("its settings are changed", "nora_wp1" in open(path(nid, "public/wp-config.php")).read() and "noraold" not in open(path(nid, "public/wp-config.php")).read()); h = open(path(nid, "public/.htaccess")).read(); ok("cPanel's PHP lines are gone", h == "# mine\n# end\n", h)
ok("the other website is not inside it", not os.path.exists(path(nid, "public/shop.net"))); ok("links stay links and nothing got out", os.path.islink(path(nid, "public/evil")) and not os.path.exists(path(nid, "public/dev")) and not os.path.lexists(path(nid, "public/hard")) and not any(os.path.exists(f"/tmp/planted{x}") for x in ("", "2", "3")))
ok("the files belong to the customer", {os.lstat(os.path.join(r, x)).st_uid for r, ds, fs in os.walk(path(nid, "public")) for x in ds + fs} == {pwd.getpwnam("nora").pw_uid})
e = open(path(s["shop.net"]["id"], "public/.env")).read(); ok("a .env file is changed", "DB_DATABASE=nora_shop" in e and "DB_USERNAME=nora_shop" in e and "secret" not in e, e); ok("files with an old name are listed", "public/index.php" in rep["shop.net"]["text"] and "had PHP 5.6" in rep["shop.net"]["text"], rep["shop.net"])
ok("the subdomain works", until(lambda: web("blog.nora.com")[1] == "blog on 8"), web("blog.nora.com"))
m = info()["mail"][0]; ok("email waits for the domain", not m["verified"])
c, r = a("POST", f"/api/mail/{m['id']}/verify", {"Force": True}); time.sleep(2)
def box(u, p):
    x = imaplib.IMAP4_SSL("127.0.0.1", 993, ssl_context=CTX); x.login(u, p); k = {}
    k["listed"] = len(x.lsub()[1])
    for q in ("INBOX", "Sent", "Work.Old"): k[q] = int(x.select(q)[1][0] or 0) if x.select(q)[0] == "OK" else -1
    b = x.select("INBOX") and x.fetch("1", "(BODY[])")[1][0][1]; x.logout(); return k, b
try: k, b = box("anna@nora.com", "old-mail-password")
except Exception as x: k, b = repr(x), b""
ok("the old password opens the mailbox, with its messages", k == {"listed": 3, "INBOX": 2, "Sent": 1, "Work.Old": 1} and b"Old message" in b, (c, r, k)); ok("a weak old password is not kept", "new one" in rep["bert@nora.com"]["text"])
ok("the upload is deleted", os.listdir("/var/lib/panel-import") == ["cpmove-noraold.tar.gz"], os.listdir("/var/lib/panel-import"))
c, r = a("PUT", U + "?file=cpmove-noraold.tar.gz"); until(lambda: I()["state"] == "ready"); a("POST", U, {"sites": ["nora.com"], "dbs": [], "boxes": ["anna@nora.com"]}); until(lambda: I()["state"] == "done"); ok("a second time nothing is overwritten", [x["ok"] for x in I()["report"]] == [False, False] and web("nora.com")[0] == 200, I()["report"])
os.remove(buf)
print("\n%s" % ("ALL PASSED" if not fails else f"{fails} FAILED")); sys.exit(bool(fails))
