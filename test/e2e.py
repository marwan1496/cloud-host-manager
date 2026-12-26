#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""End-to-end check against a freshly installed panel. Run on the server:
   python3 e2e.py panel.test owner <password>"""
import http.client, json, re, socket, ssl, subprocess, sys, time, smtplib, imaplib, threading
from email.message import EmailMessage
HOST, ADMIN, PW = sys.argv[1:4]
CTX = ssl._create_unverified_context()
fails = 0
def ok(name, cond, info=""):
    global fails
    fails += not cond
    print(("PASS " if cond else "FAIL ") + name, "" if cond else str(info)[:500], flush=True)
class S:
    def __init__(s, u=None, p=None):
        s.cookie = ""
        if u:
            c, b = s("POST", "/api/login", {"username": u, "password": p}); s.code, s.body = c, b
    def __call__(s, m, path, body=None, hdr=True, port=8443, raw=False):
        c = http.client.HTTPSConnection(HOST, port, context=CTX, timeout=600)
        h = {"Cookie": s.cookie} if s.cookie else {}
        if hdr: h["X-Panel"] = "1"
        c.request(m, path, json.dumps(body) if body is not None else None, h)
        r = c.getresponse(); d = r.read()
        for v in r.msg.get_all("Set-Cookie") or []:
            s.cookie = (s.cookie + "; " if s.cookie else "") + v.split(";")[0]
        if raw: return r.status, d.decode(errors="replace"), dict(r.getheaders())
        try: return r.status, json.loads(d)
        except Exception: return r.status, d.decode(errors="replace")
try: WEBPORT = "".join(":" + x.strip()[15:] for x in open("/etc/panel/panel.env") if x.startswith("PANEL_WEB_PORT=") and x.strip()[15:])
except OSError: WEBPORT = ""
def web(domain, path="/"):
    domain += WEBPORT # in Docker the addresses of websites have a port
    for _ in range(40):
        c = http.client.HTTPConnection("127.0.0.1", 80, timeout=60); c.request("GET", path, headers={"Host": domain})
        r = c.getresponse(); b = r.read().decode(errors="replace")
        if r.status != 502: return r.status, b
        time.sleep(.5)
    return r.status, b
P = "customer-password-1"
a = S(ADMIN, PW); ok("admin signs in", a.code == 200, a.body)
ok("wrong password is refused", S(ADMIN, "wrong-password-x").code == 401)
ok("many correct sign-ins do not lock you out", all(S(ADMIN, PW).code == 200 for _ in range(12)))
ok("calls without the panel header are refused", a("POST", "/api/plans", {}, hdr=False)[0] == 403)
ok("no session, no data", S()("GET", "/api/accounts")[0] == 401)
def plan(s, name, sites=3): s("POST", "/api/plans", {"name": name, "mem_mb": 512, "cpu_pct": 100, "max_sites": sites, "max_mailboxes": 2, "max_databases": 2, "disk_mb": 2048, "mail_mb": 1024, "terminal": True, "web_conf": True, "mail_hour": 100, "mail_day": 500}); return [p for p in s("GET", "/api/plans")[1] if p["name"] == name][0]["id"]
pid = plan(a, "Starter")
def acc(s, u, role="customer", **k):
    b = {"username": u, "password": P, "role": role, "email": u + "@example.net"}
    if role == "customer": b["plan_id"] = k.pop("plan", pid)
    return s("POST", "/api/accounts", {**b, **k})
soon = time.strftime("%Y-%m-%d", time.gmtime(time.time() + 6 * 86400))
c, r = acc(a, "alice", renews_on=soon, price_cents=12000); ok("create customer", c == 200, r); alice = r.get("id")
c, r = acc(a, "bob"); ok("create second customer", c == 200, r); bob = r.get("id")
c, r = acc(a, "resell", role="reseller"); ok("create reseller", c == 200, r)
c, r = acc(a, "family", role="client"); ok("create client login", c == 200, r); family = r.get("id")
ok("system usernames are refused", acc(a, "root")[0] != 200 and acc(a, "mysql")[0] != 200)
A, B, R = S("alice", P), S("bob", P), S("resell", P)
ok("customer signs in", A.code == 200, A.body)
c, r = A("POST", f"/api/accounts/{alice}/sites", {"domain": "php-alice.com", "kind": "php"}); ok("PHP site", c == 200, r); php = r.get("id")
s, b = web("php-alice.com"); ok("PHP site answers", s == 200 and "PHP 8.4" in b, (s, b))
c, r = A("POST", f"/api/accounts/{alice}/sites", {"domain": "node-alice.com", "kind": "node"}); ok("Node.js site", c == 200, r); node = r.get("id")
s, b = web("node-alice.com"); ok("Node.js site answers", s == 200 and "Node.js app is running" in b, (s, b))
t = time.time(); c, r = B("POST", f"/api/accounts/{bob}/sites", {"domain": "wp-bob.com", "kind": "wordpress", "title": "Bob's \"shop\" $x"}); ok("one-click WordPress", c == 200, r); wp = r.get("id"); print("     took %.0fs" % (time.time() - t))
s, b = web("wp-bob.com"); ok("WordPress answers with its title", s == 200 and "Bob&#039;s" in b or "Bob&#8217;s" in b, (s, b[:300]))
if c == 200:
    import urllib.parse
    w = r["wordpress"]; h = http.client.HTTPConnection("127.0.0.1", 80, timeout=60)
    h.request("POST", "/wp-login.php", urllib.parse.urlencode({"log": w["username"], "pwd": w["password"], "testcookie": 1}), {"Host": "wp-bob.com", "Content-Type": "application/x-www-form-urlencoded", "Cookie": "wordpress_test_cookie=WP%20Cookie%20check"})
    x = h.getresponse(); ok("WordPress admin password works", x.status == 302, x.status)
# website types, on whichever web server this machine runs
apache = 'PANEL_WEBSERVER=apache' in open("/etc/panel/panel.env").read()
print("     web server:", "Apache" if apache else "Nginx")
tid = plan(a, "Types", 9)
c, r = a("POST", "/api/accounts", {"username": "types", "password": P, "email": "types@example.net", "name": "Types", "role": "customer", "plan_id": tid}); types = r["id"]
T = S("types", P); ids = {}
def put(site, path, text):
    import pwd
    f = f"/srv/panel/types/{site}/{path}"; open(f, "w").write(text); u = pwd.getpwnam("types"); __import__("os").chown(f, u.pw_uid, u.pw_gid)
for kind, says in [("laravel", "Laravel"), ("python", "Python app is running"), ("static", "website is ready"), ("php", "website is ready")]:
    t = time.time(); c, r = T("POST", f"/api/accounts/{types}/sites", {"domain": f"{kind}-types.com", "kind": kind}); ids[kind] = r.get("id")
    ok(f"create {kind} site", c == 200, r); print("     took %.0fs" % (time.time() - t))
    st, body = web(f"{kind}-types.com"); ok(f"{kind} site answers", st == 200 and says in body, (st, body[:300]))
if ids.get("laravel"):
    ok("Laravel hides .env", web("laravel-types.com", "/.env")[0] in (403, 404) and "APP_KEY" not in web("laravel-types.com", "/../.env")[1])
    ok("Laravel handles unknown paths itself", web("laravel-types.com", "/no/such/page")[0] == 404)
    put(ids["laravel"], "routes/web.php", "<?php use Illuminate\\Support\\Facades\\{Route,DB}; Route::get('/', fn() => 'home'); Route::get('/db', fn() => 'users: '.DB::table('users')->count());")
    time.sleep(3); st, body = web("laravel-types.com", "/db"); ok("Laravel routes and database work", st == 200 and "users: 0" in body, (st, body[:300]))
put(ids["static"], "public/x.php", "<?php echo 'ran';"); st, body = web("static-types.com", "/x.php"); ok("static site never runs or shows PHP", st in (403, 404) and "echo" not in body, (st, body[:200]))
put(ids["php"], "public/index.php", "<?php echo $_SERVER['REQUEST_URI'], '|', $_SERVER['REMOTE_ADDR'], '|', extension_loaded('pdo_mysql') ? 'pdo' : 'nopdo';")
put(ids["php"], "public/.htaccess", "RewriteEngine On\nRewriteRule ^old$ /new [R=302,L]\n")
st, body = web("php-types.com", "/old"); ok(".htaccess works on Apache and is ignored on Nginx", st == (302 if apache else 200), (st, body[:200]))
st, body = web("php-types.com", "/a%2Fb?x=1") if not apache else web("php-types.com", "/index.php?x=1"); ok("PHP sees the address and the visitor", "x=1" in body and "|127.0.0.1|" in body and "pdo" in body and "nopdo" not in body, (st, body[:200]))
ok("hidden files are not served", web("php-types.com", "/.htaccess")[0] in (403, 404))
if wp and not apache: ok("WordPress uploads cannot run PHP", web("wp-bob.com", "/wp-content/uploads/x.php")[0] == 403)
if wp: ok("WordPress permalinks reach WordPress", "wp-" in web("wp-bob.com", "/wp-json/")[1] or web("wp-bob.com", "/no-such-page/")[0] == 404)
c, r = a("POST", f"/api/accounts/{types}/status", {"active": False}); ok("deactivate every type", c == 200 and all(web(f"{k}-types.com")[0] == 503 for k in ids), r)
c, r = a("POST", f"/api/accounts/{types}/status", {"active": True}); time.sleep(3); ok("activate every type", c == 200 and all(web(f"{k}-types.com")[0] == 200 for k in ids), [(k, web(f"{k}-types.com")[0]) for k in ids])
for k in ids: T("POST", f"/api/sites/{ids[k]}/restart")
time.sleep(4); ok("restart every type", all(web(f"{k}-types.com")[0] == 200 for k in ids), [(k, web(f"{k}-types.com")[0]) for k in ids])
ok("domain used by another account is refused", B("POST", f"/api/accounts/{bob}/sites", {"domain": "shop.php-alice.com", "kind": "php"})[0] == 400)
ok("customer cannot open another account", B("GET", f"/api/accounts/{alice}")[0] == 404)
ok("customer cannot restart another site", B("POST", f"/api/sites/{php}/restart")[0] == 404)
ok("customer cannot create accounts or reactivate", acc(B, "evil")[0] == 403 and B("POST", f"/api/accounts/{bob}/status", {"Active": True})[0] == 403)
ok("reseller cannot see others' customers", R("GET", f"/api/accounts/{alice}")[0] == 404 and R("GET", "/api/accounts")[1] == [] and R("GET", "/api/domains")[1] == [])
ok("reseller cannot use the admin's plan", acc(R, "carol")[0] == 400)
rp = plan(R, "Reseller small", 1); c, r = acc(R, "carol", plan=rp); ok("reseller creates a customer", c == 200, r); carol = r.get("id")
C = S("carol", P); C("POST", f"/api/accounts/{carol}/sites", {"domain": "carol.com", "kind": "php"})
c, r = C("POST", f"/api/accounts/{carol}/sites", {"domain": "carol2.com", "kind": "php"}); ok("plan limit is kept", c == 400 and "allows 1" in str(r), r)
# client with several products
c, r = a("PATCH", f"/api/accounts/{bob}", {"parent_id": family}); ok("put an account under a client", c == 200, r)
F = S("family", P); ok("client sees all own products", [x["username"] for x in F("GET", "/api/accounts")[1]] == ["bob"] and F("GET", f"/api/accounts/{bob}")[0] == 200)
ok("client cannot change plans or status", F("PATCH", f"/api/accounts/{bob}", {"plan_id": pid})[0] == 403 and F("POST", f"/api/accounts/{bob}/status", {"Active": False})[0] == 403)
ok("admin sees every domain", {"php-alice.com", "wp-bob.com", "carol.com"} <= {d["domain"] for d in a("GET", "/api/domains")[1]})
ok("one-product customer has a dashboard list", [x["username"] for x in A("GET", "/api/accounts")[1]] == ["alice"])
# DNS
def dig(n, t): 
    ip = re.search(r"local-address=(\S+)", open("/etc/powerdns/pdns.d/panel.conf").read())[1]
    return subprocess.run(["dig", "+short", f"@{ip}", n, t], capture_output=True, text=True).stdout.strip()
z = [z for z in A("GET", f"/api/accounts/{alice}")[1]["zones"] if z["domain"] == "php-alice.com"][0]
c, r = A("POST", f"/api/zones/{z['id']}/records", {"name": "shop", "type": "A", "value": "203.0.113.9", "ttl": 300}); ok("add DNS record", c == 200, r)
ok("DNS server answers with it", dig("shop.php-alice.com", "A") == "203.0.113.9", dig("shop.php-alice.com", "A"))
long = 'v=x "q" \\ ' + "k" * 400
c, r = A("POST", f"/api/zones/{z['id']}/records", {"name": "long", "type": "TXT", "value": long, "ttl": 300}); ok("long TXT record", c == 200 and dig("long.php-alice.com", "TXT").replace('" "', "") == '"' + long.replace("\\", "\\\\").replace('"', '\\"') + '"', (r, dig("long.php-alice.com", "TXT")))
ok("bad records are refused", all(A("POST", f"/api/zones/{z['id']}/records", {"ttl": 300, **x})[0] == 400 for x in [{"name": "x\ny", "type": "A", "value": "1.2.3.4"}, {"name": "x", "type": "A", "value": "1.2.3.4\n@ IN NS evil.com."}, {"name": "x", "type": "TXT", "value": "a\nb"}, {"name": "shop", "type": "CNAME", "value": "a.com"}, {"name": "x", "type": "$INCLUDE", "value": "/etc/shadow"}]))
ok("customer cannot edit another zone", B("POST", f"/api/zones/{z['id']}/records", {"name": "x", "type": "A", "value": "1.2.3.4", "ttl": 300})[0] == 404)
# email
c, r = A("POST", f"/api/accounts/{alice}/mail", {"domain": "php-alice.com"}); ok("add email domain", c == 200, r)
m = A("GET", f"/api/accounts/{alice}")[1]["mail"][0]
ok("ownership check blocks unproved domains", A("POST", f"/api/mail/{m['id']}/verify", {})[0] == 400 and A("POST", f"/api/mail/{m['id']}/verify", {"force": True})[0] == 403)
ok("admin can approve", a("POST", f"/api/mail/{m['id']}/verify", {"force": True})[0] == 200)
ok("MX and DKIM are in DNS", HOST in dig("php-alice.com", "MX") and "v=DKIM1" in dig("dkim._domainkey.php-alice.com", "TXT"))
for l in ("info", "sales"): c, r = A("POST", f"/api/mail/{m['id']}/mailboxes", {"local": l, "password": P, "quota_mb": 100})
ok("create mailboxes", c == 200, r)
ok("mailbox limit is kept", A("POST", f"/api/mail/{m['id']}/mailboxes", {"local": "third", "password": P, "quota_mb": 100})[0] == 400)
def sendmail(frm, to, login="info@php-alice.com"):
    s = smtplib.SMTP(HOST, 587, timeout=60); s.starttls(context=CTX); s.login(login, P)
    e = EmailMessage(); e["From"] = frm; e["To"] = to; e["Subject"] = "Hello there"; e["Date"] = time.strftime("%a, %d %b %Y %H:%M:%S +0000", time.gmtime()); e["Message-ID"] = f"<{time.time()}@php-alice.com>"; e.set_content("A normal test message for the panel.")
    s.send_message(e); s.quit()
time.sleep(2)
try: sendmail("info@php-alice.com", "sales@php-alice.com"); ok("send email", True)
except Exception as e: ok("send email", False, e)
def inbox(u):
    i = imaplib.IMAP4_SSL(HOST, 993, ssl_context=CTX); i.login(u, P); i.select(); n = i.search(None, "ALL")[1][0].split()
    q = i.getquotaroot("INBOX"); return ([i.fetch(x, "(RFC822)")[1][0][1].decode(errors="replace") for x in n], q)
msgs = []
for _ in range(30):
    try: msgs, quota = inbox("sales@php-alice.com")
    except Exception as e: msgs, quota = [], e
    if msgs: break
    time.sleep(1)
ok("email arrives in the inbox", bool(msgs), quota); ok("email is DKIM signed", bool(msgs) and "DKIM-Signature" in msgs[0], msgs[:1])
try: sendmail("bob@wp-bob.com", "sales@php-alice.com"); ok("sending as someone else is refused", False)
except smtplib.SMTPException: ok("sending as someone else is refused", True)
s = smtplib.SMTP(HOST, 25, timeout=30); s.ehlo()
# terminal
sys.path.insert(0, "/root")
from wsmini import Term
def term(sess, site, cmds, origin=f"https://{HOST}:8443"):
    return Term(HOST, 8443, f"/api/sites/{site}/terminal", sess.cookie, origin).run(cmds)
o = term(A, node, "id -u; node -v; pwd; ls /srv 2>&1; cat /etc/shadow; touch /usr/x; ls /site; echo D''ONE\n")
ok("terminal works inside the site", "v24" in o and "/site" in o and "server.js" in o, o)
ok("terminal cannot read or change the system", o.count("denied") + o.count("Read-only") >= 2 and re.search(r"\d{4,}\r", o), o)
ok("terminal refuses other customers and other origins", "HTTP 404" in term(B, node, "") and "HTTP 403" in term(A, node, "", "https://evil.example"))
# VS Code
c, r = A("POST", f"/api/sites/{node}/editor"); ok("VS Code starts", c == 200, r)
if c == 200:
    E = S(); path = r["url"].split(":8444")[1]
    s1 = E("GET", path, port=8444, raw=True); s2 = E("GET", "/?folder=/site", port=8444, raw=True)
    ok("VS Code opens", s1[0] == 303 and s2[0] == 200 and "code-server" in s2[1], (s1, s2[0], s2[1][:200]))
    ok("the link works only once, and only with it", S()("GET", path, port=8444)[0] == 403 and S()("GET", "/", port=8444)[0] == 403)
ok("another customer cannot open VS Code there", B("POST", f"/api/sites/{node}/editor")[0] == 404)
ok("webmail opens", "Webmail" in S()("GET", "/", port=8445, raw=True)[1])
# renewals
for _ in range(20):
    n = a("GET", "/api/notifications")[1]
    if any("alice" in x["body"] for x in n): break
    subprocess.run(["systemctl", "restart", "panel"]); time.sleep(3)
def goes_out():
    c = smtplib.SMTP("127.0.0.1", 25, timeout=20); c.mail("panel@" + HOST); r = c.rcpt("owner@example.org"); c.quit(); return r
ok("the server accepts the panel's own notices", goes_out()[0] == 250 or b"test panel on a laptop" in goes_out()[1], goes_out())
ok("renewal notice for the owner", any("alice" in x["body"] and "120.00 USD" in x["body"] for x in n), n)
c, r = a("POST", f"/api/accounts/{alice}/renew"); ok("mark as renewed", c == 200 and r["renews_on"] > soon, r)
# deactivate
c, r = a("POST", f"/api/accounts/{alice}/status", {"active": False}); ok("deactivate", c == 200, r)
ok("sites are off", web("php-alice.com")[0] == 503 and web("node-alice.com")[0] == 503)
ok("customer is signed out and locked out", A("GET", "/api/me")[0] == 401 and S("alice", P).code == 403)
try: inbox("sales@php-alice.com"); ok("mailbox login is off", False)
except Exception: ok("mailbox login is off", True)
ok("other customers stay online", web("wp-bob.com")[0] == 200)
c, r = a("POST", f"/api/accounts/{alice}/status", {"active": True}); ok("activate again", c == 200 and web("php-alice.com")[0] == 200 and S("alice", P).code == 200, r)
a("POST", f"/api/accounts/{family}/status", {"active": False}); ok("deactivating a client turns off its products", web("wp-bob.com")[0] == 503); a("POST", f"/api/accounts/{family}/status", {"active": True})
if "--limits" in sys.argv:
    A = S("alice", P)
    o = term(A, node, "node -e 'const x=[];for(;;)x.push(Buffer.alloc(5e7,1))'; echo AFTER; echo D''ONE\n")
    ok("a memory hog is stopped", "Killed" in o or "AFTER" in o, o); ok("neighbours keep answering", web("wp-bob.com")[0] == 200)
out = json.loads(subprocess.run(["runuser", "-u", "panel", "--", "paneld", "integration", "domains"], capture_output=True, text=True, env={**__import__("os").environ}).stdout)
ok("Imunify360 list of domains", out["data"]["php-alice.com"]["owner"] == "alice", out)
if "--keep" not in sys.argv:
    for u, i in (("alice", alice), ("bob", bob), ("carol", carol), ("types", types)):
        c, r = a("DELETE", f"/api/accounts/{i}?confirm={u}"); ok(f"delete {u}", c == 200, r)
    for u in ("resell", "family"):
        i = [x["id"] for x in a("GET", "/api/accounts")[1] if x["username"] == u][0]; c, r = a("DELETE", f"/api/accounts/{i}?confirm={u}"); ok(f"delete {u}", c == 200, r)
    ok("deleted sites are gone", web("php-alice.com")[0] == 404 and subprocess.run(["id", "alice"], capture_output=True).returncode != 0)
print("\n%s" % ("ALL PASSED" if not fails else f"{fails} FAILED")); sys.exit(bool(fails))
