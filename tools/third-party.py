#!/usr/bin/env python3
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
"""Writes THIRD-PARTY.txt: the licenses of everything built into the panel.
Run it after changing dependencies, once "npm ci" has run in web/."""
import json, os, re, subprocess, sys
os.chdir(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))
def run(*a, **k): return subprocess.run(a, capture_output=True, text=True, check=True, **k).stdout
def texts(d):
    names = sorted(n for n in os.listdir(d) if re.match(r"(licen[cs]e|copying|notice|patents)", n, re.I) and os.path.isfile(f"{d}/{n}"))
    return "\n\n".join(open(f"{d}/{n}", encoding="utf-8", errors="replace").read().strip() for n in names)
parts = [
    ("WP-CLI (wp-cli.phar, unchanged), https://github.com/wp-cli/wp-cli", open("deploy/images/licenses/wp-cli.txt").read().strip()),
    ("Redis Object Cache (redis-cache.tgz, unchanged), https://wordpress.org/plugins/redis-cache/", "GNU General Public License, version 3. The full text is in the archive, as redis-cache/LICENSE.md, and the archive is its source."),
    ("The Go standard library, https://go.dev", open(run("go", "env", "GOROOT").strip() + "/LICENSE").read().strip()),
]
mods = run("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}\t{{.Dir}}{{end}}{{end}}", "./...", env={**os.environ, "CGO_ENABLED": "0", "GOOS": "linux"})
parts += [(f"{n}, https://pkg.go.dev/{n.split()[0]}", texts(d)) for n, d in sorted({tuple(l.split("\t")) for l in mods.splitlines() if l})]
# what npm installs for the finished screens, and Tailwind, whose base styles are in them
dirs = set(run("npm", "ls", "--omit=dev", "--all", "--parseable", cwd="web").split("\n")[1:]) | {os.path.abspath("web/node_modules/" + n) for n in ("tailwindcss", "tw-animate-css")}
for d in sorted(x for x in dirs if x):
    p = json.load(open(d + "/package.json"))
    if p["name"].startswith("@types/"): continue
    parts.append((f"{p['name']} {p['version']} ({p.get('license')}), https://www.npmjs.com/package/{p['name']}", texts(d)))
parts.append(("shadcn/ui (web/src/components/ui), https://ui.shadcn.com", open("deploy/images/licenses/shadcn.txt").read().strip()))
none = [n for n, t in parts if not t]
with open("THIRD-PARTY.txt", "w") as f:
    f.write("Software by others that is built into the panel or comes with its installer.\nEverything else is downloaded from its makers during the installation.\n")
    for n, t in parts: f.write(f"\n{'=' * 78}\n{n}\n{'-' * 78}\n{t or 'The package names its license above and has no license file.'}\n")
print(len(parts), "parts; without a license file:", none or "none", file=sys.stderr)
