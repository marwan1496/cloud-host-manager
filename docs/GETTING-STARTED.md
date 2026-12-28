# Getting started

This page takes you from an empty server to your first website, also if you have never managed a server. The [guide](GUIDE.md) explains every feature.

**This is a beta.** Use a test server without customers or important data. See [what is not tested yet](GUIDE.md#not-done-yet).

- [Try it on your own computer](#try-it-on-your-own-computer): free, no server or domain needed
- [Install it on a server](#install-it-on-a-server)
- [Your first website](#your-first-website)
- [Your first mailbox](#your-first-mailbox)
- [Every day: status, updates, backups](#every-day)
- [When something goes wrong](#when-something-goes-wrong)
- [Remove it](#remove-it)

## Try it on your own computer

You need about 15 GB of free space, 4 GB of memory for Docker, [Git](https://git-scm.com/downloads) and [Docker Desktop](https://docs.docker.com/desktop/). Start Docker Desktop, open a terminal (on Windows, **PowerShell**) and run these lines one by one:

```bash
git clone https://github.com/marwan1496/cloud-host-manager.git
cd cloud-host-manager/docker
curl.exe -fLO https://github.com/marwan1496/cloud-host-manager/releases/download/v3.0.0-beta.3/hosting-panel-install.sh
docker compose up -d --build
```

On Mac and Linux, write `curl` instead of `curl.exe`.

The first start installs the panel, which takes some minutes. Follow it with `docker compose logs -f` until it says `The hosting panel is ready.` Press Ctrl+C to stop following. Then show your login:

```bash
docker compose exec panel cat /root/login.txt
```

Open `https://panel.localhost:8443`. The browser warns about the certificate, which is normal here: choose **Advanced**, then continue. Go on with [Your first website](#your-first-website), and use a name that ends in `.localhost`, such as `shop.localhost`. It opens at `http://shop.localhost:8080`.

Websites are visible only on your computer. HTTPS for websites and email to other people do not work here.

Stop it with `docker compose stop` and start it again with `docker compose start`. **`docker compose down` deletes everything in it.**

## Install it on a server

### 1. Get a server and a domain

- **A server (VPS)** from any provider, with **Ubuntu 26.04**, 4 GB of memory or more, 25 GB of disk or more, and a public IPv4 address. It must be new and empty: the installer sets up its own web, email and database software.
- **A domain**, such as `example.com`.

Your provider shows the server's IP address and how to sign in: a password or an SSH key. The examples here use `203.0.113.10`. Use your own address and domain instead.

### 2. Point a name at the server

Where you bought the domain, open its DNS settings and add this record:

| Type | Name | Value |
| --- | --- | --- |
| A | `panel` | `203.0.113.10` |

Now `panel.example.com` leads to your server. It can take from a few minutes to some hours. If you use Cloudflare, set the record to **DNS only**.

### 3. Open the server's terminal

On your computer, open a terminal (on Windows, **PowerShell**) and run:

```bash
ssh root@203.0.113.10
```

Some providers use another name than `root`, such as `ubuntu`. Answer `yes` to the first question. While you type the password, nothing appears on the screen.

### 4. Download and install

Run these two lines on the server:

```bash
curl -fLO https://github.com/marwan1496/cloud-host-manager/releases/download/v3.0.0-beta.3/hosting-panel-install.sh
sudo bash hosting-panel-install.sh
```

It asks a few questions. Press Enter to accept an answer in brackets.

| Question | What to answer |
| --- | --- |
| Name of this server | `panel.example.com` |
| Web server | Nginx. Choose Apache if your websites use `.htaccess` files, as many from cPanel do |
| Admin username | Press Enter for `owner` |
| Admin email | An address you read |
| Admin password | Press Enter to get a strong one. **It is shown once at the end, so save it** |

To check the download first, compare the two results of these commands:

```bash
curl -fL https://github.com/marwan1496/cloud-host-manager/releases/download/v3.0.0-beta.3/SHA256SUMS
sha256sum hosting-panel-install.sh
```

The installer closes every port it does not need. If your provider has its own firewall page, open these there: TCP 22, 25, 53, 80, 443, 465, 587, 993, 2222 and 8443 to 8446, and UDP 53.

### 5. Sign in and secure it

1. Open `https://panel.example.com:8443` and sign in. A browser warning means the certificate is not ready: it comes by itself within an hour after the name points to the server.
2. Open **Sign-in and security** and turn on two-step sign-in.

## Your first website

1. **Packages**. It sets how much an account may use. **Standard** is ready to use; change it, or add your own with **New package**.
2. **Accounts**, then **New account**. Choose **Hosting account**, a username, a password and the package. Make one for yourself or one for each customer.
3. Open the account, then **Add website**. Choose the type, such as WordPress, enter the domain and create it. The first one can take a few minutes, because its software is downloaded.
4. Point the domain at the server, as in step 2 above: an A record for `@` and one for `www`, both with the server's IP address.
5. When the domain opens your website, press **Turn on HTTPS** on it.

Change the files with **VS Code** on the website, or over SFTP with the address under **SSH**. Coming from cPanel? Use [Import from cPanel](GUIDE.md#import-from-cpanel) instead.

## Your first mailbox

1. Open the account, then **Email**, then **Add domain**.
2. Add the TXT record it shows to the domain's DNS and press **Check now**.
3. Press **Mailbox**, and choose a name and a password.
4. Open **Settings for mail apps and outside DNS**. Add the MX, SPF and DKIM records there to the domain's DNS.
5. Ask your server provider to open port 25 and to set reverse DNS to `panel.example.com`. Without both, other mail services refuse your email.

Read email with **Webmail** in the menu. For Outlook or a phone, use the incoming and outgoing settings from step 4.

## Every day

Run these on the server:

| To do this | Run |
| --- | --- |
| See if every part works | `sudo panel status` |
| Set a new password for `owner` | `sudo panel reset-password owner` |
| Update the panel | Download the newer installer from [Releases](https://github.com/marwan1496/cloud-host-manager/releases), then `sudo panel update hosting-panel-install.sh` |

- **PHP, Node.js and Python** get their security fixes by themselves. Everything else is on the **Updates** page.
- **Backups** are made every night, but on the same server. On the **Backups** page, add a second place and save the key somewhere else. Without them, a broken disk takes your backups too.

## When something goes wrong

| What you see | What to do |
| --- | --- |
| The installer stops | It shows the reason. Fix it and run the same command again; it continues. The full log is `/var/log/panel-install.log` |
| "this version supports Ubuntu 26.04 only" | Reinstall the server with Ubuntu 26.04 at your provider |
| "something already listens on" | The server is not empty. Use a new one |
| The panel does not open | Check the DNS record, your provider's firewall (port 8443) and `sudo panel status` |
| "Some website software did not download" | `sudo systemctl restart panel-images` |
| **Turn on HTTPS** fails | The domain does not lead to the server yet. Wait and try again |
| Email does not arrive | Look at **Deliveries** on the Email page, then check port 25, reverse DNS and the records |

Still stuck? [Open an issue](https://github.com/marwan1496/cloud-host-manager/issues/new/choose) with the last lines of the log. Remove passwords and real domains first.

## Remove it

- **On your computer:** in the `docker` folder, `docker compose down --volumes --rmi local`. This deletes the panel and everything in it.
- **On a server:** there is no uninstaller. Save what you need, then reinstall the server's Ubuntu at your provider.
