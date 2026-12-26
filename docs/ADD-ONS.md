# Add-ons: Imunify360, JetBackup and your own links

cPanel plugins are written against cPanel's own code, so the cPanel versions of these products cannot run here unchanged. Both vendors also support servers without cPanel, and that is what these steps use.

**Neither product has been installed on this panel yet.** Each needs a paid or trial licence. What has been tested is the list of accounts and domains that Imunify360 reads from the panel. Try each one on a spare server first.

## Imunify360 (malware scanner and firewall)

Vendor guides: [other panels](https://docs.imunify360.com/control_panel_integration/), [installation](https://docs.imunify360.com/installation/).

1. As root, create the scripts that give Imunify360 the panel's accounts:

   ```bash
   mkdir -p /opt/panel-imunify /etc/sysconfig/imunify360
   for x in panel_info users admins domains; do
     cat > /opt/panel-imunify/$x <<X
   #!/bin/bash
   set -ae; . /etc/panel/panel.env
   exec runuser -u panel -- /usr/local/bin/paneld integration $x
   X
   done
   printf '#!/bin/bash\nexec systemctl reload nginx\n' > /opt/panel-imunify/reload
   chmod 700 /opt/panel-imunify/*
   /opt/panel-imunify/domains   # prints your domains
   ```

2. Tell Imunify360 about them before you run its installer:

   ```bash
   cat > /etc/sysconfig/imunify360/integration.conf <<'X'
   [paths]
   ui_path = /srv/imunify-ui

   [integration_scripts]
   panel_info = /opt/panel-imunify/panel_info
   users = /opt/panel-imunify/users
   admins = /opt/panel-imunify/admins
   domains = /opt/panel-imunify/domains

   [web_server]
   server_type = nginx
   graceful_restart_script = /opt/panel-imunify/reload

   [malware]
   basedir = /srv/panel
   X
   ```

If you installed the panel with Apache, write `apache2` instead of `nginx` in the `reload` script and `server_type = apache` in the settings.

3. Install it with your licence key, using the command in the vendor's guide.

What to know before you buy:

- The malware scanner reads website files under `/srv/panel`, so it fits this design.
- Its web firewall needs the ModSecurity module for your web server. The panel does not set that up.
- PHP runs inside containers here. The vendor's guide does not mention containers, so ask them whether Proactive Defense, which hooks into PHP, works with that.
- Its own web page needs PHP on the server, which the panel does not install. Without it, use the `imunify360-agent` command, or serve the page yourself.

## JetBackup 5 (backups to another place)

The panel has its own backups, also to a second place. You need JetBackup only if you want its features.

Vendor guides: [requirements](https://docs.jetbackup.com/v5.3/adminpanel/generalInformation.html), [getting started](https://docs.jetbackup.com/v5.3/adminpanel/gettingStarted.html).

1. Install the **Linux** edition with the vendor's command. Its page uses port 3035, which the firewall blocks. Open it first, as shown under "Security that is set up for you" in the [guide](GUIDE.md#security-that-is-set-up-for-you).
2. It treats Linux users as accounts, so your hosting accounts should appear by username. Check that they do.
3. Add directory backups for the data that is not in an account's folder:
   - `/srv/panel`: website files
   - `/var/vmail`: mailboxes
   - `/etc/panel`, `/var/lib/rspamd/dkim` and `/var/lib/powerdns`: settings, email signing keys and DNS
4. Back up the databases: all MariaDB databases, all databases of the PostgreSQL cluster `customers` on port 5433, and the database `panel` on the main PostgreSQL (accounts, packages and renewals). `sudo panel backup` saves only the last one. MongoDB-type databases live in `/srv/panel/<account>/mongo`; stop them before you copy that folder.
5. Restore one website and one mailbox before you rely on it. A backup that was never restored is not proven.

## Your own links

**Add-ons**, then **Add a link**, puts any tool in the panel's menu, such as your billing system or support page.
