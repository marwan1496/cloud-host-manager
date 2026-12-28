# CHM: Cloud Host Manager

[![Build](https://github.com/marwan1496/cloud-host-manager/actions/workflows/build.yml/badge.svg)](https://github.com/marwan1496/cloud-host-manager/actions/workflows/build.yml) [![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue)](LICENSE) ![Status: beta](https://img.shields.io/badge/status-beta-orange)

**A free, open-source hosting panel for one Ubuntu server.** Websites, email, databases, DNS, backups and a separate login for every customer, installed with one command.

Created and led by **[Marwan Shokry](https://github.com/marwan1496)**, who had the idea: managing a server should be easy for anyone. Written with the help of Claude, Anthropic's AI assistant.

[Getting started](docs/GETTING-STARTED.md) · [Guide](docs/GUIDE.md) · [Changelog](CHANGELOG.md) · [Contribute](CONTRIBUTING.md) · [Report a security problem](SECURITY.md)

![The overview page, with accounts, renewals and server health](docs/screenshots/overview.png)

> [!WARNING]
> **This is a beta. Use it on a test server only.**
> It has run on a test server and in Docker, never on a real public server with customers. Nobody outside the project has tested its security. HTTPS from the real Let's Encrypt and email to outside services such as Gmail are not tested yet. The full list is under [Not done yet](docs/GUIDE.md#not-done-yet).

## What it does

- **Websites:** WordPress, Laravel, PHP, Node.js, Python and static HTML, each in its own container, with a choice of versions and automatic security fixes
- **Email:** mailboxes, webmail, spam filter, sending limits
- **Databases:** MySQL, PostgreSQL and MongoDB-type, opened from the panel already signed in
- **For developers:** VS Code in the browser, terminal, SSH, Git deploy, staging copies, scheduled jobs, workers, Redis-type cache
- **For the owner:** packages, resellers, staff roles, renewals, monitoring, nightly encrypted backups, DNS
- **Moving in:** import websites, databases and mailboxes from a cPanel backup
- Nginx or Apache, chosen at installation

| | |
| --- | --- |
| ![Choosing a website type](docs/screenshots/add-website.png) | ![A customer's websites](docs/screenshots/customer-websites.png) |
| ![Server monitoring](docs/screenshots/monitoring.png) | ![Versions and updates](docs/screenshots/updates.png) |
| ![Backups](docs/screenshots/backups.png) | ![Dark colors](docs/screenshots/overview-dark.png) |

## Install

You need a **new, empty** server with Ubuntu 26.04, 4 GB of memory, a public IPv4 address, and a name such as `panel.example.com` that points to it.

```bash
curl -fLO https://github.com/marwan1496/cloud-host-manager/releases/download/v3.0.0-beta.3/hosting-panel-install.sh
sudo bash hosting-panel-install.sh
```

It asks a few questions, sets up the firewall and installs everything. Then open `https://panel.example.com:8443`, add a package, an account and your first website.

**New to servers?** [Getting started](docs/GETTING-STARTED.md) explains every step: the server, the domain, the installation, the first website and mailbox, updates and common problems.

**To try it on your computer first,** use [Docker](docs/GETTING-STARTED.md#try-it-on-your-own-computer). Everything stays in one container that you can delete.

## Contribute

Bug reports, fixes, translations and ideas are welcome. The most useful thing right now is to install it on a spare server and say what broke. Start with [CONTRIBUTING.md](CONTRIBUTING.md).

## Support the project

CHM is free. If it helps you, you can [sponsor Marwan Shokry on GitHub](https://github.com/sponsors/marwan1496). Bug reports and stars help too.

## Built with

Go, React, TypeScript, shadcn/ui, PostgreSQL and Podman, with Nginx or Apache, MariaDB, Postfix, Dovecot, Rspamd, PowerDNS and restic.

## License

Copyright (C) 2026 Marwan Shokry and contributors. Created by [Marwan Shokry](https://github.com/marwan1496).

[GNU Affero General Public License, version 3](LICENSE), with additional terms in [NOTICE](NOTICE). You may use, change and share it, also for business. If you offer a changed version to others, also over a network, you must share your changed source under the same license and keep the creator's credit.

Software by others that comes with the installer is listed in [THIRD-PARTY.txt](THIRD-PARTY.txt).

cPanel, WHM, WordPress and the other product names here belong to their owners. This project is not connected to them.
