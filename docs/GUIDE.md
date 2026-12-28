# Guide

How to install and use CHM. [Back to the front page](../README.md)

**This is a beta. Do not put paying customers on it yet.** Read [Not done yet](#not-done-yet) below.

## Install with one command

You need a new, empty server with Ubuntu 26.04, a public IPv4 address, 4 GB of memory or more, and a name for it such as `panel.example.com` that points to it.

Download the installer on the server and run it. It is one file with everything of the panel inside.

```bash
curl -fLO https://github.com/marwan1496/cloud-host-manager/releases/download/v3.0.0-beta.2/hosting-panel-install.sh
sudo bash hosting-panel-install.sh
```

It asks for:

1. The server's name
2. The web server: Nginx or Apache
3. The admin username, email and password (leave the password empty to get a strong one)

Then it installs everything by itself. After it finishes, website software keeps downloading in the background for a few minutes.

To install without questions:

```bash
sudo bash hosting-panel-install.sh --host panel.example.com --web nginx --admin owner --email you@example.com --yes
```

### On your own computer, with Docker

For trying the panel. Everything runs in one container that you can delete, and only your computer can open it. It needs [Docker Desktop](https://docs.docker.com/desktop/setup/install/windows-install/) on Windows. Run:

```bash
git clone https://github.com/marwan1496/cloud-host-manager.git
cd cloud-host-manager/docker
curl -fLO https://github.com/marwan1496/cloud-host-manager/releases/download/v3.0.0-beta.2/hosting-panel-install.sh
docker compose up -d --build
docker compose exec panel cat /root/login.txt
```

The first start installs the panel and downloads a few GB. When `https://panel.localhost:8443` opens, sign in with the login from the second command. The browser shows a certificate warning, which is normal here.

| Address | What opens |
| --- | --- |
| `https://panel.localhost:8443` | The panel |
| `http://shop.localhost:8080` | A website you added as `shop.localhost`. Use names that end in `.localhost` |
| Port 2222 | SSH and SFTP per website |

- **Stop:** `docker compose stop`. **Start again:** `docker compose start`.
- **Update**, keeping your data: put the new `hosting-panel-install.sh` in the `docker` folder, then run `docker compose cp hosting-panel-install.sh panel:/opt/` and `docker compose exec panel bash /opt/hosting-panel-install.sh --yes`.
- **Remove everything**, websites and databases too: `docker compose down --volumes --rmi local`. Do not run `docker compose down` for anything else, because it deletes the panel's data.
- No firewall is set up, email to outside addresses is refused, and HTTPS for websites does not work here.

You can also install without Docker in a separate Ubuntu 26.04, by adding `--laptop --host panel.localhost` to the command above. Podman, which runs the websites, adds its own routing rules for containers inside the container or that Ubuntu; they block no port of your computer.

### Updating

Run the same file again to update the panel or to continue after an interruption. Nothing your customers have is removed. Updating from version 2 works the same way and takes about five minutes.

After the first install:

1. Open `https://panel.example.com:8443` and turn on two-step sign-in under **Sign-in and security**.
2. Create name servers `ns1` and `ns2` for your domain where you bought it, both pointing to the server.
3. Ask your server provider to set reverse DNS to the server's name, and to open port 25. Without both, other mail services refuse your email.
4. Add a plan, then an account.

When the server's name points to the server, the panel gets a trusted certificate by itself within an hour and keeps it renewed. Until then the browser shows a warning.

## The `panel` command

| Command | What it does |
| --- | --- |
| `sudo panel status` | Shows whether every part runs |
| `sudo panel update FILE` | Installs a newer installer file |
| `sudo panel check-updates` | Checks PHP, Node.js, Python and the rest now |
| `sudo panel reset-password owner` | Sets a new password |
| `sudo panel terminal on` | Turns on the whole-server terminal and shows its key |
| `sudo panel backup` | Saves the panel's own data to `/var/backups/panel` |

## Nginx or Apache

You choose once for the whole server. Only the one you choose is installed.

| | Nginx | Apache |
| --- | --- | --- |
| Good for | Speed and many visitors | Websites that depend on `.htaccess` |
| PHP, WordPress and Laravel | PHP-FPM behind Nginx | PHP inside Apache |
| `.htaccess` files | Ignored | Work |

To change later, run the installer with `--web apache` or `--web nginx`. The panel rewrites the settings of every website. Expect a short interruption, and check websites that depend on `.htaccess` before you move to Nginx.

## Website types

A customer picks the type, and the panel writes the web server settings, starts the website and connects the domain.

| Type | What you get |
| --- | --- |
| WordPress | Installed, with a database and an admin login |
| Laravel | Installed, with a database, `.env` and Composer |
| PHP | Served from the `public` folder |
| Node.js | Runs `npm start`. The app must listen on `process.env.PORT` |
| Python | Runs `start.sh` |
| Static HTML | Files only, PHP is off |
| n8n | Installed. Off for customers, because n8n's licence does not allow hosting it for clients without an agreement (license@n8n.io) |

Each website also has its own version, page cache, web server settings, SSH and SFTP on port 2222, scheduled jobs and visitor statistics. Customers turn their own websites on and off. On Apache, Node.js and Python websites have no web server settings of their own.

## Versions and updates

- **Automatic:** every six hours the panel looks for newer releases inside each version, such as 8.4.28 to 8.4.29, and moves the websites. If a website stops working after that, it goes back to the old release and you get a notice.
- **By you:** **Updates** has buttons for more versions of PHP, Node.js and Python, and for updating Ubuntu, the web server, databases and email.
- A website never moves to another version, such as 8.4 to 8.5, unless someone chooses it.

## Databases

| Type | What runs | Tool |
| --- | --- | --- |
| MySQL | MariaDB | phpMyAdmin |
| PostgreSQL | PostgreSQL, separate from the panel's own | Adminer |
| MongoDB | FerretDB on PostgreSQL. It speaks MongoDB's language but is not MongoDB, so test apps that use rare features. MongoDB's own licence does not suit hosting it for customers | DbGate |

One website can use all three. The tools open from the panel already signed in.

## Backups

Every night after 03:00 the panel saves the websites, databases and email of each account, and its own data. They are encrypted with [restic](https://restic.net/), and only changes take new space. They stay for 14 days. The super admin changes the hour and the days on the Backups page.

- **Restore:** open an account, then Backups, and choose one website, database or mailbox. The panel saves the present state first, so you can go back. A mailbox only gets its missing messages back. MongoDB databases of one account go back together.
- **By hand:** a customer can make 5 backups a day, and download a website as a zip file.
- **A second place:** add storage that works like Amazon S3 on the Backups page. Without it, a broken disk takes the backups too.
- **The key:** "Show the key" on the same page. Keep it outside the server. Without it nobody can read the backups.

## Staging copies

Any website except n8n can have a copy to try changes on, with its own files and its own MySQL and PostgreSQL databases. Search engines are asked to skip it. When it is right, "Put live" copies the files, the databases or both back, and the panel saves the live website first so you can undo it. MongoDB databases, scheduled jobs and workers are not copied, and neither are WordPress networks (multisite).

## Git deploy

Connect a website to a repository and a branch on GitHub, GitLab or any address that works with Git. For a private repository, the panel shows a key to add to it, for reading only. The panel looks for changes every five minutes, or at once when the repository calls the address the panel shows. You can give commands to run after each update, and go back to an earlier version. Submodules and Git LFS are not supported.

## Workers and Redis-type cache

- **Workers:** up to five programs per website that always run, such as a Laravel queue. They start again if they stop.
- **Cache:** a private [Valkey](https://valkey.io/) for one website, 64 MB, which works with anything made for Redis. WordPress is connected to it by itself.

## Import from cPanel

Open an account, then **Import from cPanel** (admin, staff who manage accounts, and resellers). Upload a full account backup from cPanel, or a `cpmove` file from WHM, or put a very large one in `/var/lib/panel-import` on the server. The panel shows what is in it, and you choose what to bring:

- Websites, with addon domains and subdomains as websites of their own. WordPress and `.env` settings get the new database names. For other websites, the panel lists the files where you must change them.
- MySQL databases.
- Mailboxes with their messages. Their passwords keep working, except very old ones.

Not brought over, but listed for you: parked domains, scheduled jobs, forwarded addresses, DNS records of other services, and folders outside the websites. PostgreSQL databases are not brought over.

Afterwards, point the domains to this server, press "Turn on HTTPS" on each website and verify the domains under Email.

## Package limits

A package limits what one hosting account can use. All websites of the account share it, together with their workers, caches and MongoDB-type databases.

| Limit | What happens at the limit |
| --- | --- |
| Processor | The account's websites get slower. Others do not |
| Memory | A program of that account is stopped and started again |
| Storage | Files and databases share it. Websites stay online, but new files and new database rows are refused |
| Disk speed | Reading and writing files gets slower for that account only |

A new server has one package, **Standard**, which new accounts get unless you choose another. **Make default** on the Packages page changes that.

**Disk speed** has three choices:

- **Estimated for this server** (the standard choice). About 10 minutes after it starts for the first time, the panel measures the disk for 12 seconds. A package then gets the same part of that speed as of the processors: one core on a server with four is a quarter. It is never less than a tenth or more than half. **Measure again** on the Packages page repeats it, for example after you change the disk.
- **My own numbers**, in MB and in small reads or writes a second.
- **No limit**.

It needs a real disk under `/srv/panel`. Docker and ZFS do not offer that, and the Packages page then says so.

**MySQL and PostgreSQL** run once for all customers, so a package cannot give them a processor or memory limit per account. These limits apply instead:

- Each of the two may use at most three quarters of the processors, 60% of the measured disk speed, and 40% (MySQL) or 25% (PostgreSQL) of the memory. At least 512 MB each, and more when you gave MariaDB a bigger buffer pool.
- Each database may have 30 connections at once, and a query stops after two minutes. A customer can switch off the two minutes in their own connection, so it protects against mistakes, not against someone who means harm.
- Temporary files of one connection stop at 2 GB.

So a heavy database can still slow down other databases of the same type, but not the whole server.

All customers together never get the last quarter of the memory (512 MB to 4 GB). It stays free for the panel, email and the shared databases. If you sell more than the server has, busy accounts still slow each other down.

When storage is full, MySQL still allows changing and deleting rows. PostgreSQL becomes read-only for websites; open the database from the panel to delete data there. A customer can switch the read-only setting off in their own connection, so for PostgreSQL this too protects against mistakes, not against someone who means harm. Storage is measured every ten minutes.

## Email limits

Each package says how many emails an hour and a day an account may send. Email over the limit waits. An account that goes far past it is stopped, you and the customer get a notice, and the customer sends an appeal from the Email page. You answer it under **Email**.

## Security that is set up for you

- **Firewall:** everything is closed except SSH, 80 and 443 (websites), 8443 (panel), 8444 (VS Code), 8445 (webmail), 8446 (database tools), 2222 (SSH per website), 53 (DNS), and 25, 465, 587 and 993 (email).
- **Password guessing:** an address that keeps trying wrong passwords for SSH or email is blocked, for longer each time.
- **SSH:** if you installed while signed in with an SSH key, password sign-in to SSH is turned off.
- **Websites:** each one runs in its own container, cannot send email directly on port 25 and cannot read the provider's internal server data.
- **Updates:** Ubuntu security updates install by themselves.
- **Server terminal:** off until you run `sudo panel terminal on`. It asks for its own code each time and records every session.

To open one more port, for example 3035:

```bash
echo 'tcp dport 3035 accept' > /etc/panel/firewall.d/3035.nft
systemctl reload panel-firewall
```

## Who can do what

| Login | Sees |
| --- | --- |
| Super admin | Everything, including updates, the server terminal and roles |
| Staff | The menus of their role: Support, Billing, Email manager, or roles you make |
| Reseller | Only the accounts they created |
| Client | All the hosting accounts you put under this one login |
| Customer | Their own hosting account |
| Team member | The menus a customer chose for them, for example email only |

Deactivating an account stops its websites, databases, sign-in, terminal and mailboxes and keeps all data. Email that arrives meanwhile is kept.

## How it works

- `paneld` is the web app and API. It has no root rights.
- `panel-agent` runs as root and accepts only a fixed list of checked jobs from `paneld`.
- Each account is a Linux user with its own memory, processor and disk speed limits and its own network. Each website runs in its own container as that user, without extra rights.
- Containers are started by the system, not by each customer.

## Not done yet

Never tested, because it needs a real server or a public domain:

- A certificate from the real Let's Encrypt. Only a test copy of it was used.
- Email to and from outside services such as Gmail.
- A backup from a real cPanel server. The import was tested with a sample made to match cPanel's description.
- An update sent by GitHub itself. The same kind of call was sent from the test server.
- A busy server with many customers.
- An outside security test.

Missing or limited:

- Backups restore into a panel that still works. Moving everything to a new server from the second copy is not one click: the files, databases and email can be taken out with [restic](https://restic.readthedocs.io/) and the key, by hand.
- No forwarded email addresses yet.
- Storage limits are enforced by the file system only when the server's disk is ext4. On other disks the panel measures storage every ten minutes, and an account over its limit cannot add files until there is space again. MySQL and PostgreSQL databases are measured every ten minutes on every disk, so they can go over the limit for that long.
- MySQL and PostgreSQL are shared by all customers, with [limits for each database](#package-limits). A database server of its own for each customer is not possible yet.
- One server only. Both name servers are the same machine.
- LiteSpeed Cache cannot store pages on Nginx or Apache. The panel's own page cache does that job instead. OpenLiteSpeed is not supported yet.
- The terminal inside VS Code has no PHP or Node.js. Use the panel's Terminal page.
- Old versions such as PHP 7.4 get no security fixes. Add them only for a website that cannot move.
- No mobile app. The panel works in a phone's browser.
