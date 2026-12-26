#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""End-to-end check of deploying from Git. Run on the server:
   python3 git.py panel.test owner <password>
It needs git and sshd: a private repository is served from this machine."""
import os, pwd, sys, tempfile, threading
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
a("POST", "/api/plans", {"name": "Git", "mem_mb": 1024, "cpu_pct": 200, "max_sites": 9, "max_mailboxes": 2, "max_databases": 9, "disk_mb": 0, "mail_mb": 0, "terminal": True, "web_conf": True, "mail_hour": 50, "mail_day": 500})
plan = [p for p in a("GET", "/api/plans")[1] if p["name"] == "Git"][0]["id"]
def acc(u): return a("POST", "/api/accounts", {"username": u, "password": P, "role": "customer", "email": u + "@example.net", "plan_id": plan})[1]["id"]
gina, eve = acc("gina"), acc("evelyn"); B, E = S("gina", P), S("evelyn", P)
def path(i, p): return f"/srv/panel/gina/{i}/{p}"

# a Git server that lets one key in
top = tempfile.mkdtemp(); os.chmod(top, 0o755)
sh("useradd", "-m", "-d", top + "/home", "-s", "/bin/sh", "gitty"); sh("usermod", "-p", "*", "gitty")
def git(*c, d=top + "/work"): r = sh("git", "-c", "safe.directory=*", "-c", "user.name=Gina G", "-c", "user.email=g@example.net", *c, cwd=d); assert not r.returncode, r.stderr; return r.stdout.strip()
os.mkdir(top + "/work"); git("init", "-qb", "main"); sh("git", "init", "-q", "--bare", "-b", "main", top + "/repo.git")
def push(files, msg, *gone):
    for n, t in files.items(): os.makedirs(os.path.dirname(f"{top}/work/{n}") or ".", exist_ok=True); open(f"{top}/work/{n}", "w").write(t)
    for n in gone: os.remove(f"{top}/work/{n}")
    sh("chown", "-R", "root", top + "/repo.git"); git("add", "-A"); git("commit", "-qm", msg); git("push", "-q", top + "/repo.git", "HEAD:main"); sh("chown", "-R", "gitty", top + "/repo.git"); return git("rev-parse", "HEAD")
sh("ssh-keygen", "-qt", "ed25519", "-N", "", "-f", top + "/hostkey"); os.makedirs("/run/sshd", exist_ok=True)
open(top + "/conf", "w").write(f"Port 2299\nHostKey {top}/hostkey\nAuthorizedKeysFile {top}/keys\nPasswordAuthentication no\nStrictModes no\nUsePAM no\nPidFile none\n"); open(top + "/keys", "w").close(); os.chmod(top + "/keys", 0o644)
srv = subprocess.Popen(["/usr/sbin/sshd", "-D", "-e", "-f", top + "/conf"], stderr=subprocess.DEVNULL)
ip = sh("hostname", "-I").stdout.split()[0]; URL = f"ssh://gitty@{ip}:2299{top}/repo.git"

try:
    c, r = B("POST", f"/api/accounts/{gina}/sites", {"domain": "gina.com", "kind": "node"}); i = r["id"]; ok("Node.js website", c == 200, r)
    app = 'const v = require("./version"); require("http").createServer((q, r) => { r.end("v" + v + " " + require("fs").existsSync("built.txt")) }).listen(process.env.PORT)'
    pkg = '{"name":"x","version":"1.0.0","scripts":{"start":"node app.js"}}'
    one = push({"package.json": pkg, "app.js": app, "version.js": "module.exports = 1", "old.txt": "x"}, "First <b>version</b>")
    def G(): return B("GET", f"/api/sites/{i}/git")[1]
    key = G()["key"]; ok("the website has a key of its own", key.startswith("ssh-ed25519 ") and G()["key"] == key, key)
    cfg = {"url": URL, "branch": "main", "folder": "", "command": "echo building; echo yes > built.txt", "node_command": "", "auto": False}
    c, r = B("POST", f"/api/sites/{i}/git", cfg); ok("a repository that does not know the key is refused", c == 400 and "deploy key" in str(r), r)
    open(top + "/keys", "w").write(key + "\n")
    c, r = B("POST", f"/api/sites/{i}/git", {**cfg, "branch": "nope"}); ok("a missing branch is refused", c == 400 and "no branch nope" in str(r), r)
    for bad_url in ("ext::sh -c id", "--upload-pack=id", "file:///etc", "/srv/panel", "http://x.com/a", "https://x.com/a;id", "git@h:-x", "ssh://-oProxyCommand=id/x"): 
        c, r = B("POST", f"/api/sites/{i}/git", {**cfg, "url": bad_url}); c == 400 and "must look like" in str(r) or ok("refuses " + bad_url, False, r)
    ok("odd folders are refused", all(B("POST", f"/api/sites/{i}/git", {**cfg, "folder": x})[0] == 400 for x in ("../x", "a/../../b", "a b", "$(id)", ".home")))
    c, r = B("POST", f"/api/sites/{i}/git", cfg); ok("the repository is connected", c == 200, r)
    ok("a stranger cannot see or use it", all(x in (403, 404) for x in (E("GET", f"/api/sites/{i}/git")[0], E("POST", f"/api/sites/{i}/git", cfg)[0], E("POST", f"/api/sites/{i}/deploy", {})[0])))
    open(path(i, ".env"), "w").write("KEEP=1")
    def deploy(**k):
        c, r = B("POST", f"/api/sites/{i}/deploy", k); until(lambda: not G()["deploys"][0]["running"], 120); return (G()["deploys"][0]) if c == 200 else r
    d = deploy(); ok("deploy", d["ok"] and d["commit"] == one and d["author"] == "Gina G" and d["message"] == "First <b>version</b>" and "building" in d["output"], d)
    ok("the website runs it", until(lambda: web("gina.com")[1] == "v1 true", 20), web("gina.com")); ok("other files stay", open(path(i, ".env")).read() == "KEEP=1")
    two = push({"version.js": "module.exports = 2"}, "Second", "old.txt"); d = deploy(); ok("the second version", d["ok"] and until(lambda: web("gina.com")[1] == "v2 true", 20), (d, web("gina.com"))); ok("deleted files go away", not os.path.exists(path(i, "old.txt")))
    c, r = B("POST", f"/api/sites/{i}/git", {**cfg, "command": "grep -q 'exports = 3' version.js && { echo broken build; exit 3; } || true"}); push({"version.js": "module.exports = 3"}, "Third")
    d = deploy(); ok("a failed command is shown", not d["ok"] and "broken build" in d["output"] and "code 3" in d["output"], d); ok("and the old files come back", open(path(i, "version.js")).read() == "module.exports = 2" and web("gina.com")[1] == "v2 true")
    first = [x for x in G()["deploys"] if x["commit"] == one][0]["id"]; d = deploy(id=first); ok("go back to the first version", d["ok"] and d["commit"] == one and until(lambda: web("gina.com")[1] == "v1 true", 20) and os.path.exists(path(i, "old.txt")), d)
    ok("the public cannot read the history", web("gina.com", "/.home/deploy.git/HEAD")[1].startswith("v1"))
    # by itself
    c, r = B("POST", f"/api/sites/{i}/git", {**cfg, "auto": True}); four = push({"version.js": "module.exports = 4"}, "Fourth"); hook = G()["git"]["hook"]
    def poke(u): 
        x = http.client.HTTPSConnection(HOST, 8443, context=CTX, timeout=20); x.request("POST", u[u.index("/hooks"):], b"{}"); return x.getresponse().status
    ok("a wrong webhook address does nothing", poke("/hooks/git/abc") == 404); ok("the webhook answers", [poke(hook) for _ in range(5)] == [202] * 5)
    ok("the push is online by itself", until(lambda: web("gina.com")[1] == "v4 true", 60), G()["deploys"][:2]); time.sleep(3); ok("five calls made one deploy", [x["message"] for x in G()["deploys"]].count("Fourth") == 1 and G()["deploys"][0]["who"] == "", G()["deploys"][:3])
    poke(hook); time.sleep(6); ok("no new commit, no new deploy", [x["message"] for x in G()["deploys"]].count("Fourth") == 1)
    # a link in the repository leads nowhere outside the website
    os.symlink("/etc", top + "/work/old.txt"); push({"version.js": "module.exports = 5"}, "A link"); poke(hook); until(lambda: web("gina.com")[1] == "v5 true"); ok("links stay inside", os.path.islink(path(i, "old.txt")))
    # a static website that Node.js builds, in a folder
    c, r = B("POST", f"/api/accounts/{gina}/sites", {"domain": "page.com", "kind": "static"}); n = r["id"]; k2 = B("GET", f"/api/sites/{n}/git")[1]["key"]; ok("each website has another key", k2 != key); open(top + "/keys", "a").write(k2 + "\n")
    c, r = B("POST", f"/api/sites/{n}/git", {**cfg, "folder": "app", "command": "", "node_command": "node -e 'require(\"fs\").writeFileSync(\"../public/index.html\", \"made by \" + process.version + require(\"./version\"))'"}); ok("static website connected", c == 200, r)
    B("POST", f"/api/sites/{n}/deploy", {}); until(lambda: not B("GET", f"/api/sites/{n}/git")[1]["deploys"][0]["running"], 120); d = B("GET", f"/api/sites/{n}/git")[1]["deploys"][0]; ok("Node.js builds a static website", d["ok"] and web("page.com")[1].startswith("made by v") and web("page.com")[1].endswith("5"), (d, web("page.com")))
    ok("disconnect", B("DELETE", f"/api/sites/{n}/git")[0] == 200 and B("POST", f"/api/sites/{n}/deploy", {})[0] == 400 and web("page.com")[1].startswith("made by"))
    B("DELETE", f"/api/sites/{n}?confirm=page.com"); ok("the key goes with the website", not os.path.exists(f"/var/lib/panel-agent/git/{n}.key"))
finally:
    srv.terminate(); sh("userdel", "gitty"); sh("rm", "-rf", top)
print("\n%s" % ("ALL PASSED" if not fails else f"{fails} FAILED")); sys.exit(bool(fails))
