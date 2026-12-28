#!/bin/bash
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
#
# Installs the panel on a new Ubuntu 26.04 server. Run as root without
# arguments and it asks what it needs, or answer in advance:
#   install.sh --host panel.example.com --web nginx --admin owner --email you@example.com --yes
# On your own computer, add --laptop: the panel then runs for testing only. The
# firewall, password-guess blocking and system settings are written but never
# switched on, and email to the outside is refused.
# Optional settings: PANEL_ADMIN_PASSWORD, PANEL_IPV4, PANEL_NAMESERVERS
# Running it again updates the panel and keeps all data. Running it with
# another --web moves every website to that web server.
set -Eeuo pipefail
umask 022
cd "$(dirname "$0")"
stop() { echo "Stopped: $*" >&2; exit 1; }
[ "$(id -u)" = 0 ] || stop "run this as root, for example with sudo."
. /etc/os-release
[ "$ID $VERSION_ID" = "ubuntu 26.04" ] || stop "this version supports Ubuntu 26.04 only. This server runs $PRETTY_NAME."

[ -d /run/systemd/system ] || stop "systemd is not running. In WSL, add [boot] systemd=true to /etc/wsl.conf and start Ubuntu again."
HOST="" WEB="" ADMIN="" EMAIL="" YES="" LAPTOP="" PW=${PANEL_ADMIN_PASSWORD:-}
UPDATE=""
STARTED=""
if [ -f /etc/panel/panel.env ]; then # installed before, or stopped halfway: keep the earlier answers
  STARTED=1
  . /etc/panel/panel.env
  HOST=$PANEL_HOST EMAIL=${PANEL_EMAIL:-} WEB=${PANEL_WEBSERVER:-nginx} ADMIN=${PANEL_ADMIN:-} LAPTOP=${PANEL_LAPTOP:-}
  [ ! -f /etc/panel/installed ] || UPDATE=1
fi
OLDWEB=$WEB
while [ $# -gt 0 ]; do
  case $1 in
    --host) HOST=${2:-} ;; --web) WEB=${2:-} ;; --admin) ADMIN=${2:-} ;; --email) EMAIL=${2:-} ;;
    --yes) YES=1; shift; continue ;;
    --laptop) [ -z "$STARTED" ] || [ -n "$LAPTOP" ] || stop "this is already installed as a server."; LAPTOP=1; shift; continue ;;
    *) stop "unknown option $1. Use --host, --web, --admin, --email, --laptop and --yes." ;;
  esac
  [ $# -ge 2 ] || stop "$1 needs a value."
  shift 2
done

good_host() { [[ $1 =~ ^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z][a-z0-9-]*[a-z0-9]$ ]]; }
good_web() { [ "$1" = nginx ] || [ "$1" = apache ]; }
good_admin() { [[ $1 =~ ^[a-z][a-z0-9]{2,15}$ ]]; }
good_email() { [[ $1 =~ ^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}$ ]]; }
good_pw() { [ -z "$1" ] || [ ${#1} -ge 12 ]; }
# ask VARIABLE check "question" "default" "what to say when it is wrong"
ask() {
  local v=${!1}
  if [ -z "$v" ]; then
    { : </dev/tty; } 2>/dev/null || stop "no $1 given, and there is no keyboard to ask. $5"
    while :; do
      read -r -p "$3${4:+ [$4]}: " v </dev/tty
      v=${v:-$4}
      [ "$1" = WEB ] && case $v in 1) v=nginx ;; 2) v=apache ;; esac
      if [ -n "$v" ] && "$2" "$v"; then break; fi
      echo "  $5"
    done
  fi
  "$2" "$v" || stop "$5"
  printf -v "$1" %s "$v"
}
if [ -z "$UPDATE" ]; then
  echo
  echo "CHM setup. Press Enter to accept an answer in [brackets]."
  echo
  FQDN=$(hostname -f 2>/dev/null || true); good_host "$FQDN" || FQDN=""
  ask HOST good_host "Name of this server, such as panel.example.com" "$FQDN" "Give a full name such as panel.example.com, in lowercase."
  if [ -z "$WEB" ] && [ -z "$YES" ]; then
    echo "Web server for every website on this server:"
    echo "  1) Nginx   faster with many visitors, uses less memory"
    echo "  2) Apache  runs .htaccess files, best when you move sites from cPanel"
  fi
  [ -z "$YES" ] || WEB=${WEB:-nginx}
  ask WEB good_web "Your choice" 1 "Answer 1 for Nginx or 2 for Apache."
  ask ADMIN good_admin "Admin username" owner "Use 3 to 16 lowercase letters and numbers, starting with a letter."
  ask EMAIL good_email "Admin email" "" "Give an email address you read, such as you@example.com."
  if [ -z "$PW" ] && [ -z "$YES" ]; then
    while :; do
      read -r -s -p "Admin password, 12 characters or more [make one for me]: " PW </dev/tty; echo
      if good_pw "$PW"; then break; fi
      echo "  Use 12 characters or more."
    done
  fi
  good_pw "$PW" || stop "the admin password needs 12 characters or more."
  # another web or mail server here means this is not an empty server
  USED=$(ss -Hltn 'sport = :80 or sport = :443 or sport = :25' | awk '{print $4}' | grep -v '^127\.\|^\[::1\]' || true)
  [ -z "$USED" ] || [ -n "$STARTED" ] || stop "something already listens on: $(echo $USED). Use a new, empty server."
fi
good_web "$WEB" || stop "--web must be nginx or apache."
good_host "$HOST" || stop "the server name must look like panel.example.com."
[ "$(awk '/MemTotal/{print int($2/1024)}' /proc/meminfo)" -ge 1800 ] || stop "the server needs 2 GB of memory or more; 4 GB is better."
FREE=12; [ -z "$UPDATE" ] || FREE=3
[ "$(df -Pm / | awk 'NR==2{print $4}')" -ge $((FREE * 1000)) ] || stop "the server needs $FREE GB of free disk space or more."
IPV4=${PANEL_IPV4:-$(ip -4 route get 1.1.1.1 | grep -oP 'src \K[0-9.]+')}
DOMAIN=${HOST#*.}
NS=${PANEL_NAMESERVERS:-ns1.$DOMAIN ns2.$DOMAIN}

# SSH stays open on the ports it uses now, including the one of this session.
SSHPORTS=$({ command -v sshd >/dev/null && { sshd -T 2>/dev/null | awk '$1=="port"{print $2}'; systemctl show ssh.socket -p Listen --value 2>/dev/null | grep -oP ':\K[0-9]+(?= )'; }; echo "${SSH_CONNECTION:-}" | awk '{print $4}'; } | grep -E '^[0-9]+$' | sort -un | paste -sd, || true)
TCP=${SSHPORTS:+$SSHPORTS,}25,53,80,443,465,587,993,2222,8443,8444,8445,8446

if [ -z "$UPDATE" ] && [ -z "$YES" ]; then
  echo
  echo "  Server name   $HOST ($IPV4)"
  echo "  Web server    $([ $WEB = nginx ] && echo Nginx || echo Apache)"
  echo "  Admin         $ADMIN, $EMAIL"
  if [ -n "$LAPTOP" ]; then echo "  Laptop mode   for testing only: no firewall and no system security changes"; else
  echo "  Open ports    ${SSHPORTS:+$SSHPORTS (SSH), }80 443 (websites), 8443 8444 8445 8446 (panel, editor, webmail, databases),"
  echo "                2222 (SSH and SFTP into single websites), 25 465 587 993 (email), 53 (DNS). Everything else is closed."
  fi
  echo
  read -r -p "Install now? [Y/n]: " A </dev/tty
  case $A in ""|y|Y|yes) ;; *) stop "nothing was changed." ;; esac
fi

LOG=/var/log/panel-install.log
: >> $LOG; chmod 600 $LOG
exec 3>&1 >>$LOG 2>&1
echo "=== $(date) $HOST $WEB"
trap 'set +e; echo "It stopped at line $LINENO. The last lines of $LOG:" >&3; tail -n 12 $LOG >&3; echo "Fix the cause and run the same command again; it continues safely." >&3; exit 1' ERR
N=0
step() { N=$((N+1)); printf '%s  %s/9  %s\n' "$(date +%H:%M:%S)" $N "$1" >&3; echo "--- $1"; }

step "Installing software"
export DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1
echo "postfix postfix/main_mailer_type select No configuration" | debconf-set-selections
echo "man-db man-db/auto-update boolean false" | debconf-set-selections
systemctl stop unattended-upgrades apt-daily.service apt-daily-upgrade.service 2>/dev/null || true
APT="apt-get -q -o DPkg::Lock::Timeout=300 -o Acquire::Retries=3"
$APT update
[ $WEB = apache ] && WEBPKG=apache2 || WEBPKG=nginx
# nothing may start before its settings and the firewall are in place
if [ ! -e /usr/sbin/policy-rc.d ]; then
  printf '#!/bin/sh\nexit 101\n' > /usr/sbin/policy-rc.d; chmod 755 /usr/sbin/policy-rc.d
  trap 'rm -f /usr/sbin/policy-rc.d' EXIT
fi
packages() {
$APT install -y -o Dpkg::Options::=--force-unsafe-io podman $WEBPKG postfix dovecot-core dovecot-imapd dovecot-lmtpd rspamd redis-server \
  postgresql mariadb-server certbot openssl pdns-server pdns-backend-sqlite3 sqlite3 nftables fail2ban unattended-upgrades bind9-dnsutils quota restic
}
packages || { sleep 5; dpkg --configure -a || true; packages; } # systemd may be restarting itself during its own update
rm -f /usr/sbin/policy-rc.d
sync

step "${LAPTOP:+Laptop mode, checking only: }Closing every port that is not needed"
mkdir -p /etc/panel/firewall.d
cat > /etc/panel/firewall.nft <<X
# The panel's firewall. The installer writes this file. To open another port,
# add a file such as /etc/panel/firewall.d/backup.nft with this line:
#   tcp dport 3035 accept
# and run: systemctl reload panel-firewall
table inet panel_firewall
delete table inet panel_firewall
table inet panel_firewall {
  chain input {
    type filter hook input priority filter; policy drop;
    ct state vmap { established : accept, related : accept, invalid : drop }
    iifname "lo" accept
    ip protocol icmp icmp type { echo-request, destination-unreachable, time-exceeded, parameter-problem } limit rate 20/second accept
    meta l4proto ipv6-icmp icmpv6 type { echo-request, destination-unreachable, packet-too-big, time-exceeded, parameter-problem, nd-router-advert, nd-neighbor-solicit, nd-neighbor-advert, mld-listener-query } accept
    udp sport 67 udp dport 68 accept
    ip6 saddr fe80::/10 udp dport 546 accept
    iifname "podman*" meta l4proto { tcp, udp } th dport 53 accept
    tcp dport { $TCP } accept
    udp dport 53 accept
    include "/etc/panel/firewall.d/*.nft"
  }
  chain forward {
    type filter hook forward priority filter; policy accept;
    # websites may not send email directly (spam) or read the cloud provider's server data
    iifname "podman*" tcp dport 25 reject
    iifname "podman*" ip daddr 169.254.169.254 reject
  }
}
X
cat > /usr/local/sbin/panel-firewall <<'X'
#!/bin/bash
# A mistake in an extra file must not leave the server without a firewall.
nft -f /etc/panel/firewall.nft && exit
echo "A file in /etc/panel/firewall.d has a mistake. The standard rules are on, without your extra ports." >&2
grep -v '^ *include ' /etc/panel/firewall.nft | nft -f -
X
chmod 755 /usr/local/sbin/panel-firewall
cat > /etc/systemd/system/panel-firewall.service <<'X'
[Unit]
Description=Hosting panel firewall
DefaultDependencies=no
Wants=network-pre.target
Before=network-pre.target shutdown.target
Conflicts=shutdown.target
After=local-fs.target
[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/local/sbin/panel-firewall
ExecReload=/usr/local/sbin/panel-firewall
ExecStop=/usr/sbin/nft delete table inet panel_firewall
[Install]
WantedBy=sysinit.target
X
nft -c -f /etc/panel/firewall.nft
systemctl daemon-reload
if [ -z "$LAPTOP" ]; then
systemctl enable panel-firewall
systemctl restart panel-firewall
if command -v ufw >/dev/null && ufw status | grep -q "^Status: active"; then ufw disable; fi # two firewalls would block each other
fi

step "${LAPTOP:+Laptop mode, skipping: }Applying security settings"
SSHNOTE=""
if [ -z "$LAPTOP" ]; then
cat > /etc/sysctl.d/90-panel.conf <<'X'
net.ipv4.tcp_syncookies = 1
net.ipv4.conf.all.accept_redirects = 0
net.ipv4.conf.default.accept_redirects = 0
net.ipv6.conf.all.accept_redirects = 0
net.ipv6.conf.default.accept_redirects = 0
net.ipv4.conf.all.send_redirects = 0
net.ipv4.conf.all.accept_source_route = 0
net.ipv4.conf.all.rp_filter = 2
net.ipv4.icmp_echo_ignore_broadcasts = 1
kernel.dmesg_restrict = 1
kernel.kptr_restrict = 2
kernel.unprivileged_bpf_disabled = 2
kernel.yama.ptrace_scope = 1
fs.protected_symlinks = 1
fs.protected_hardlinks = 1
fs.protected_fifos = 2
fs.protected_regular = 2
fs.suid_dumpable = 0
X
sysctl -e --system >/dev/null || true
cat > /etc/apt/apt.conf.d/52panel <<'X'
APT::Periodic::Update-Package-Lists "1";
APT::Periodic::Unattended-Upgrade "1";
X
# Password sign-in to SSH is switched off only when this very session came in
# with a key, so nobody is locked out.
if command -v sshd >/dev/null; then
  printf 'MaxAuthTries 6\nLoginGraceTime 30\nX11Forwarding no\nPermitEmptyPasswords no\n' > /etc/ssh/sshd_config.d/00-panel.conf
  read -r CIP CPORT _ <<<"${SSH_CONNECTION:-}" || true
  if [ -n "${CPORT:-}" ] && journalctl -q --no-pager -b -g "Accepted publickey for .* from $CIP port $CPORT " | grep -q .; then
    printf 'PasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitRootLogin prohibit-password\n' >> /etc/ssh/sshd_config.d/00-panel.conf
    SSHNOTE="SSH now accepts keys only."
  elif sshd -T 2>/dev/null | grep -q '^passwordauthentication yes'; then
    SSHNOTE="SSH still accepts passwords. Sign in with a key and run this installer again to switch them off."
  fi
  if sshd -t; then systemctl try-reload-or-restart ssh || true; else rm /etc/ssh/sshd_config.d/00-panel.conf; fi
fi
cat > /etc/fail2ban/jail.d/panel.local <<X
[DEFAULT]
backend = systemd
banaction = nftables[type=allports]
banaction_allports = nftables[type=allports]
# 10.88.0.0/16 is the webmail container, which signs in for every customer
ignoreip = 127.0.0.1/8 ::1 10.88.0.0/16
findtime = 10m
maxretry = 6
bantime = 1h
bantime.increment = true
bantime.maxtime = 1w
[sshd]
enabled = true
port = ${SSHPORTS:-22}
[postfix-sasl]
enabled = true
journalmatch = _SYSTEMD_UNIT=postfix.service
[dovecot]
enabled = true
X
# Dovecot 2.4 words its log differently from what fail2ban's own rule expects
cat > /etc/fail2ban/filter.d/dovecot.local <<'X'
[Definition]
failregex = %(known/failregex)s
            ^Login aborted: [^\(]*\(auth failed, \d+ attempts[^\)]*\) \(\w+\): user=<<F-USER>[^>]*</F-USER>>,(?: method=\S+,)? rip=<HOST>,
X
systemctl enable fail2ban
systemctl restart fail2ban
else
  systemctl disable --now fail2ban
fi

step "Setting up the panel's own user and database"
id panel >/dev/null 2>&1 || useradd --system --home-dir /nonexistent --shell /usr/sbin/nologin panel
id vmail >/dev/null 2>&1 || useradd --system --home-dir /var/vmail --create-home --shell /usr/sbin/nologin vmail
chmod 700 /var/vmail
systemctl enable --now postgresql mariadb redis-server
# Customers get a PostgreSQL of their own, apart from the panel's data. It has
# no network port; websites reach it through a socket.
install -d -m 755 -o postgres -g postgres /var/lib/panel-postgres
PGV=$(ls /etc/postgresql | sort -V | tail -n 1)
if [ ! -d "/etc/postgresql/$PGV/customers" ]; then
  pg_createcluster "$PGV" customers -p 5433 --start-conf=auto -- --auth-local=scram-sha-256 --encoding=UTF8 --locale=C.UTF-8
  cat > "/etc/postgresql/$PGV/customers/conf.d/panel.conf" <<'X'
listen_addresses = ''
unix_socket_directories = '/var/lib/panel-postgres'
max_connections = 200
shared_buffers = 128MB
password_encryption = scram-sha-256
X
  printf 'local all postgres peer\nlocal all all scram-sha-256\n' > "/etc/postgresql/$PGV/customers/pg_hba.conf"
  systemctl daemon-reload
fi
# One customer's heavy query must not fill the disk with temporary files or use
# up every connection. The agent limits the processor, memory and disk speed.
echo 'temp_file_limit = 2GB' > "/etc/postgresql/$PGV/customers/conf.d/panel-limits.conf"
MYCNF=/etc/mysql/mariadb.conf.d/90-panel.cnf
MYSET=$'[mariadbd]\nmax_connections = 300\nmax_tmp_session_space_usage = 2G'
if [ "$(cat $MYCNF 2>/dev/null)" != "$MYSET" ]; then echo "$MYSET" > $MYCNF; systemctl restart mariadb; fi
systemctl restart "postgresql@$PGV-customers"
if [ -n "$UPDATE" ]; then # a way back, in case the new version does not start
  install -d -m 700 /var/backups/panel
  runuser -u postgres -- pg_dump panel | gzip > "/var/backups/panel/panel-$(date +%Y%m%d-%H%M%S).sql.gz"
  ls -t /var/backups/panel/panel-*.sql.gz | tail -n +11 | xargs -r rm --
  for b in paneld panel-agent; do cp -p /usr/local/bin/$b /var/backups/panel/$b.old; done
fi
runuser -u postgres -- psql -tAc "select 1 from pg_roles where rolname='panel'" | grep -q 1 || runuser -u postgres -- createuser panel
runuser -u postgres -- psql -tAc "select 1 from pg_database where datname='panel'" | grep -q 1 || runuser -u postgres -- createdb -O panel panel
install -m 755 paneld panel-agent /usr/local/bin/
install -m 755 panel-images panel-https panel /usr/local/sbin/
install -D -m 755 -t /usr/local/lib/panel panel-sftp
install -D -m 644 -t /usr/local/share/doc/panel LICENSE NOTICE THIRD-PARTY.txt
install -d -m 750 /var/log/panel
install -D -m 644 -t /usr/local/lib/panel Containerfile.php wp-cli.phar
rm -rf /usr/local/lib/panel/redis-cache && tar xzf redis-cache.tgz --no-same-owner -C /usr/local/lib/panel && chmod -R a+rX /usr/local/lib/panel/redis-cache
mkdir -p /etc/panel/tls /var/lib/panel-acme
chmod 755 /etc/panel /etc/panel/firewall.d
chmod 700 /etc/panel/tls
if [ ! -f /etc/panel/tls/cert.pem ]; then
  openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 3650 -subj "/CN=$HOST" \
    -addext "subjectAltName=DNS:$HOST" -keyout /etc/panel/tls/key.pem -out /etc/panel/tls/cert.pem
fi
[ -f /etc/panel/tls/ca.pem ] || cat /etc/panel/tls/cert.pem /etc/ssl/certs/ca-certificates.crt > /etc/panel/tls/ca.pem
chmod 600 /etc/panel/tls/key.pem
cat > /etc/panel/panel.env <<X
PANEL_HOST=$HOST
PANEL_IPV4=$IPV4
PANEL_NAMESERVERS="$NS"
PANEL_EMAIL=$EMAIL
PANEL_ADMIN=$ADMIN
PANEL_WEBSERVER=$WEB
PANEL_LAPTOP=$LAPTOP
PANEL_WEB_PORT=${PANEL_WEB_PORT:-}
X
touch /etc/panel/agent.env
sed -i '/^PANEL_WEBSERVER=/d; /^PANEL_WEB_PORT=/d' /etc/panel/agent.env
[ -z "${PANEL_WEB_PORT:-}" ] || echo "PANEL_WEB_PORT=$PANEL_WEB_PORT" >> /etc/panel/agent.env
echo "PANEL_WEBSERVER=$WEB" >> /etc/panel/agent.env
chmod 640 /etc/panel/*.env

step "Setting up email"
[ -f /etc/postfix/main.cf ] || touch /etc/postfix/main.cf
postconf -e "myhostname=$HOST" "mydestination=localhost" "inet_interfaces=all" "mynetworks=127.0.0.0/8 [::1]/128" \
  "compatibility_level=3.10" "smtputf8_enable=no" "disable_vrfy_command=yes" "message_size_limit=52428800" \
  "smtpd_tls_cert_file=/etc/panel/tls/cert.pem" "smtpd_tls_key_file=/etc/panel/tls/key.pem" "smtpd_tls_security_level=may" \
  "smtp_tls_security_level=may" "virtual_mailbox_domains=texthash:/etc/postfix/panel-domains" \
  "virtual_mailbox_maps=texthash:/etc/postfix/panel-mailboxes" "virtual_transport=lmtp:unix:private/dovecot-lmtp" \
  "smtpd_sender_login_maps=texthash:/etc/postfix/panel-senders" "smtpd_sasl_type=dovecot" "smtpd_sasl_path=private/auth" \
  "smtpd_relay_restrictions=permit_mynetworks,permit_sasl_authenticated,reject_unauth_destination" \
  "smtpd_recipient_restrictions=permit_mynetworks,reject_unauth_destination" \
  "smtpd_milters=inet:127.0.0.1:11332" "non_smtpd_milters=inet:127.0.0.1:11332" "milter_default_action=tempfail" \
  "smtpd_client_connection_rate_limit=60"
postconf -M "submission/inet=submission inet n - y - - smtpd" "smtps/inet=smtps inet n - y - - smtpd"
for s in submission smtps; do
  postconf -P "$s/inet/smtpd_sasl_auth_enable=yes" "$s/inet/smtpd_client_restrictions=permit_sasl_authenticated,reject" \
    "$s/inet/smtpd_sender_restrictions=reject_sender_login_mismatch" "$s/inet/smtpd_recipient_restrictions=permit_sasl_authenticated,reject" \
    "$s/inet/smtpd_client_message_rate_limit=600" \
    "$s/inet/smtpd_end_of_data_restrictions=check_policy_service,inet:127.0.0.1:9003"
done
[ -e /etc/aliases ] || echo 'postmaster: root' > /etc/aliases
newaliases
postconf -P "submission/inet/smtpd_tls_security_level=encrypt" "smtps/inet/smtpd_tls_wrappermode=yes"
touch /etc/postfix/panel-domains /etc/postfix/panel-mailboxes /etc/postfix/panel-senders
[ -f /etc/dovecot/panel-users ] || install -m 640 -g dovecot /dev/null /etc/dovecot/panel-users
sed -i 's/^!include auth-system.conf.ext/#&/' /etc/dovecot/conf.d/10-auth.conf
VU=$(id -u vmail) VG=$(id -g vmail)
cat > /etc/dovecot/conf.d/99-panel.conf <<X
protocols = imap lmtp
mail_driver = maildir
mail_path = ~/Maildir
mail_inbox_path =
mail_home = /var/vmail/%{user | domain}/%{user | username}
mail_uid = $VU
mail_gid = $VG
first_valid_uid = $VU
auth_username_format = %{user | lower}
auth_mechanisms = plain login
auth_allow_cleartext = no
ssl_server_cert_file = /etc/panel/tls/cert.pem
ssl_server_key_file = /etc/panel/tls/key.pem

passdb passwd-file {
  passwd_file_path = /etc/dovecot/panel-users
}
userdb passwd-file {
  passwd_file_path = /etc/dovecot/panel-users
  fields {
    uid = $VU
    gid = $VG
    home = /var/vmail/%{user | domain}/%{user | username}
  }
}
mail_plugins {
  quota = yes
}
quota "User quota" {
}
protocol imap {
  mail_plugins {
    imap_quota = yes
  }
}
protocol lmtp {
  auth_username_format = %{user | lower}
}
service lmtp {
  unix_listener /var/spool/postfix/private/dovecot-lmtp {
    mode = 0600
    user = postfix
    group = postfix
  }
}
service auth {
  unix_listener /var/spool/postfix/private/auth {
    mode = 0600
    user = postfix
    group = postfix
  }
}
X
mkdir -p /etc/rspamd/local.d /var/lib/rspamd/dkim
echo 'servers = "127.0.0.1";' > /etc/rspamd/local.d/redis.conf
cat > /etc/rspamd/local.d/dkim_signing.conf <<'X'
path = "/var/lib/rspamd/dkim/$domain.$selector.key";
selector = "dkim";
sign_local = false;
X
cat > /etc/rspamd/local.d/worker-proxy.inc <<'X'
bind_socket = "127.0.0.1:11332";
milter = yes;
timeout = 60s;
upstream "local" { default = yes; self_scan = yes; }
X

step "Setting up DNS"
if [ ! -f /var/lib/powerdns/panel.sqlite3 ]; then
  sqlite3 /var/lib/powerdns/panel.sqlite3 < "$(find /usr/share -path '*sqlite3*' -name 'schema.sqlite3.sql' | head -1)"
  chown pdns:pdns /var/lib/powerdns/panel.sqlite3
fi
rm -f /etc/powerdns/pdns.d/bind.conf
cat > /etc/powerdns/pdns.d/panel.conf <<X
launch=gsqlite3
gsqlite3-database=/var/lib/powerdns/panel.sqlite3
zone-cache-refresh-interval=0
local-address=$(ip -4 route get 1.1.1.1 | grep -oP 'src \K[0-9.]+')
X

step "Setting up the web server"
if [ $WEB = nginx ]; then
  systemctl disable --now apache2 2>/dev/null || true
  mkdir -p /etc/nginx/panel /var/cache/nginx
  rm -f /etc/nginx/sites-enabled/default
  cat > /etc/nginx/conf.d/panel.conf <<X
server_tokens off;
map \$http_upgrade \$panel_upgrade { default upgrade; '' ''; }
log_format panel_visits '\$panel_site\t\$msec\t\$request_time\t\$body_bytes_sent\t\$status\t\$upstream_cache_status\t\$remote_addr\t\$request_method\t\$uri\t\$http_referer\t\$http_user_agent';
proxy_cache_path /var/cache/nginx/panel levels=1:2 keys_zone=panel:50m max_size=2g inactive=30m use_temp_path=off;
# visitors who are signed in or have a basket never see or fill the page cache
map "\$http_cookie \$http_authorization" \$panel_private {
  default 0;
  "~*(wordpress_logged_in|wp-postpass|comment_author|woocommerce_|sess|basic |bearer )" 1;
}
include /etc/nginx/panel/*.conf;
server {
  listen 80 default_server;
  listen [::]:80 default_server;
  set \$panel_site 0; # the visits log needs it even before the first website
  location /.well-known/acme-challenge/ { root /var/lib/panel-acme; }
  location / { return 404; }
}
server {
  listen 80;
  listen [::]:80;
  server_name $HOST;
  location /.well-known/acme-challenge/ { root /var/lib/panel-acme; }
  location / { return 302 https://$HOST:8443/; }
}
server {
  listen 443 ssl default_server;
  listen [::]:443 ssl default_server;
  ssl_reject_handshake on;
}
X
  # a newer nginx.conf from Ubuntu may already set this
  grep -rqE '^\s*server_tokens' /etc/nginx/nginx.conf && sed -i '1d' /etc/nginx/conf.d/panel.conf
  for x in "8443 9000" "8444 9001" "8445 9002" "8446 9004"; do
    set -- $x
    cat >> /etc/nginx/conf.d/panel.conf <<X
server {
  listen $1 ssl;
  listen [::]:$1 ssl;
  http2 on;
  server_name $HOST;
  ssl_certificate /etc/panel/tls/cert.pem;
  ssl_certificate_key /etc/panel/tls/key.pem;
  add_header Strict-Transport-Security "max-age=31536000" always;
  client_max_body_size 128m;
  location / {
    proxy_pass http://127.0.0.1:$2;
    proxy_http_version 1.1;
    proxy_set_header Host \$http_host;
    proxy_set_header X-Real-IP \$remote_addr;
    proxy_set_header X-Forwarded-For \$remote_addr;
    proxy_set_header X-Forwarded-Proto https;
    proxy_set_header Upgrade \$http_upgrade;
    proxy_set_header Connection \$panel_upgrade;
    proxy_read_timeout 3600s;
  }
}
X
  done
else
  systemctl disable --now nginx 2>/dev/null || true
  mkdir -p /etc/apache2/panel /var/lib/panel-acme/rev
  a2enmod -q proxy proxy_http ssl http2 headers rewrite alias setenvif cache cache_disk
  install -d -o www-data -g www-data /var/cache/apache2/panel
  # keeps each website's page cache under 500 MB
  cat > /etc/systemd/system/panel-cache.service <<'X'
[Service]
Type=oneshot
Nice=15
ExecStart=/bin/sh -c 'for d in /var/cache/apache2/panel/*/; do [ -d "$d" ] && htcacheclean -n -t -p "$d" -l 500M; done; exit 0'
X
  printf '[Timer]\nOnCalendar=hourly\nRandomizedDelaySec=600\n[Install]\nWantedBy=timers.target\n' > /etc/systemd/system/panel-cache.timer
  systemctl daemon-reload; systemctl enable --now panel-cache.timer
  a2dissite -q 000-default || true
  cat > /etc/apache2/sites-available/000-panel.conf <<X
ServerName $HOST
ServerTokens Prod
ServerSignature Off
TraceEnable Off
SSLProtocol -all +TLSv1.2 +TLSv1.3
ProxyRequests Off
Listen 8443
Listen 8444
Listen 8445
Listen 8446
<Directory /var/lib/panel-acme>
  Require all granted
</Directory>
# names that no website uses
<VirtualHost *:80>
  ServerName unknown.invalid
  Alias /.well-known/acme-challenge/ /var/lib/panel-acme/.well-known/acme-challenge/
  RewriteEngine On
  RewriteRule ^/\.well-known/acme-challenge/ - [L]
  RewriteRule ^ - [R=404,L]
</VirtualHost>
<VirtualHost *:80>
  ServerName $HOST
  Alias /.well-known/acme-challenge/ /var/lib/panel-acme/.well-known/acme-challenge/
  RewriteEngine On
  RewriteRule ^/\.well-known/acme-challenge/ - [L]
  RewriteRule ^ https://$HOST:8443/ [R=302,L]
</VirtualHost>
<VirtualHost *:443>
  ServerName unknown.invalid
  SSLEngine on
  SSLStrictSNIVHostCheck on
  SSLCertificateFile /etc/panel/tls/cert.pem
  SSLCertificateKeyFile /etc/panel/tls/key.pem
  Redirect 404 /
</VirtualHost>
X
  for x in "8443 9000" "8444 9001" "8445 9002" "8446 9004"; do
    set -- $x
    cat >> /etc/apache2/sites-available/000-panel.conf <<X
<VirtualHost *:$1>
  ServerName $HOST
  Protocols h2 http/1.1
  SSLEngine on
  SSLCertificateFile /etc/panel/tls/cert.pem
  SSLCertificateKeyFile /etc/panel/tls/key.pem
  Header always set Strict-Transport-Security "max-age=31536000"
  LimitRequestBody 134217728
  AllowEncodedSlashes NoDecode
  ProxyPreserveHost On
  ProxyTimeout 3600
  RequestHeader set X-Real-IP "%{REMOTE_ADDR}s"
  RequestHeader unset X-Forwarded-For
  RequestHeader set X-Forwarded-Proto https
  ProxyPass / http://127.0.0.1:$2/ upgrade=websocket nocanon retry=0
</VirtualHost>
X
  done
  echo 'IncludeOptional /etc/apache2/panel/*.conf' >> /etc/apache2/sites-available/000-panel.conf
  a2ensite -q 000-panel
fi
if [ ! -e /proc/net/if_inet6 ]; then # IPv6 is switched off
  [ $WEB = apache ] || sed -i '/listen \[::\]/d' /etc/nginx/conf.d/panel.conf
  echo 'listen = *' >> /etc/dovecot/conf.d/99-panel.conf
  postconf -e "inet_protocols=ipv4"
fi

step "Starting the panel"
cat > /etc/systemd/system/panel-images.service <<'X'
[Unit]
Description=Download the software that websites run on
After=network-online.target
Wants=network-online.target
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/panel-images
TimeoutStartSec=1800
Nice=5
X
cat > /etc/systemd/system/panel-https.service <<'X'
[Unit]
Description=Get a trusted certificate for the panel's own address
After=network-online.target
[Service]
Type=oneshot
ExecStart=/usr/local/sbin/panel-https
X
cat > /etc/systemd/system/panel-https.timer <<'X'
[Unit]
Description=Try hourly until the panel has a trusted certificate
[Timer]
OnBootSec=10min
OnUnitActiveSec=1h
[Install]
WantedBy=timers.target
X
cat > /etc/systemd/system/panel-agent.service <<'X'
[Unit]
Description=Hosting panel agent (root)
After=network.target
[Service]
EnvironmentFile=/etc/panel/agent.env
ExecStart=/usr/local/bin/panel-agent
RuntimeDirectory=panel-agent
Restart=always
[Install]
WantedBy=multi-user.target
X
cat > /etc/systemd/system/panel.service <<'X'
[Unit]
Description=Hosting panel
After=postgresql.service panel-agent.service
Wants=panel-agent.service
[Service]
User=panel
EnvironmentFile=/etc/panel/panel.env
ExecStart=/usr/local/bin/paneld
Restart=always
RestartSec=2
StateDirectory=panel
StateDirectoryMode=0700
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
CapabilityBoundingSet=
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
MemoryDenyWriteExecute=yes
[Install]
WantedBy=multi-user.target
X
mkdir -p /etc/containers/systemd /var/lib/panel-webmail
chown 33:33 /var/lib/panel-webmail
cat > /etc/containers/systemd/panel-webmail.container <<X
[Unit]
Description=Webmail
Wants=panel-images.service
After=panel-images.service
[Container]
ContainerName=panel-webmail
Image=docker.io/roundcube/roundcubemail:latest-apache
PublishPort=127.0.0.1:9002:80
AddHost=$HOST:host-gateway
Volume=/var/lib/panel-webmail:/var/roundcube/db
Volume=/etc/panel/tls/ca.pem:/etc/panel-ca.pem:ro
Volume=/etc/panel/webmail.php:/var/roundcube/config/panel.php:ro
Environment=ROUNDCUBEMAIL_DEFAULT_HOST=ssl://$HOST ROUNDCUBEMAIL_DEFAULT_PORT=993 ROUNDCUBEMAIL_SMTP_SERVER=tls://$HOST ROUNDCUBEMAIL_SMTP_PORT=587
NoNewPrivileges=true
[Service]
Restart=always
TimeoutStartSec=600
[Install]
WantedBy=multi-user.target
X
cat > /etc/panel/webmail.php <<X
<?php
\$config['imap_conn_options'] = ['ssl' => ['verify_peer' => true, 'cafile' => '/etc/panel-ca.pem', 'peer_name' => '$HOST']];
\$config['smtp_conn_options'] = ['ssl' => ['verify_peer' => true, 'cafile' => '/etc/panel-ca.pem', 'peer_name' => '$HOST']];
\$config['use_https'] = true;
\$config['product_name'] = 'Webmail';
X
chmod 644 /etc/panel/webmail.php
if [ -z "$LAPTOP" ] && [ ! -e /etc/panel/quota-on ] && [ "$(findmnt -no FSTYPE /)" = ext4 ]; then
  # the file system itself stops an account at its storage limit
  if mount -o remount,usrjquota=aquota.user,jqfmt=vfsv1 / && quotacheck -cum / && quotaon -u /; then
    awk '$2=="/" && $3=="ext4" && $4!~/usrjquota/ {$4=$4",usrjquota=aquota.user,jqfmt=vfsv1"} {print}' /etc/fstab > /etc/fstab.panel && cat /etc/fstab.panel > /etc/fstab
    rm -f /etc/fstab.panel; systemctl enable quotaon 2>/dev/null || true
    touch /etc/panel/quota-on
  else echo "file system limits are not available here; the panel measures storage itself"; fi
fi
grep -q PANEL_TEST_NO_LIMITS=1 /etc/panel/agent.env && sed -i '/^NoNewPrivileges/a PidsLimit=0' /etc/containers/systemd/panel-webmail.container
# a slow or failed start, for example right after a restart of the server, is tried again
for s in postfix dovecot rspamd mariadb pdns nginx apache2; do
  install -d /etc/systemd/system/$s.service.d
  printf '[Unit]\nStartLimitIntervalSec=0\n[Service]\nRestart=on-failure\nRestartSec=10\nTimeoutStartSec=300\n' > /etc/systemd/system/$s.service.d/panel.conf
done
systemctl daemon-reload
systemctl start --no-block panel-images
[ $WEB = apache ] && WEBSVC=apache2 || WEBSVC=nginx
systemctl enable $WEBSVC panel-agent panel panel-https.timer
# Postfix makes its folders on its first start, and Dovecot puts sockets in them.
[ -z "$LAPTOP" ] || postconf -e "default_transport = error:this is a test panel on a laptop, it does not send email outside"
systemctl restart postfix
systemctl restart rspamd dovecot pdns $WEBSVC panel-agent panel panel-https.timer
systemctl restart --no-block panel-webmail
systemctl start unattended-upgrades || true

for _ in $(seq 60); do curl --noproxy "*" -fsko /dev/null "https://127.0.0.1:8443/" && break; sleep 1; done
if ! curl --noproxy "*" -fsko /dev/null "https://127.0.0.1:8443/"; then
  [ -n "$UPDATE" ] || false
  echo "The new version did not start, so the one from before is back." >&3
  for b in paneld panel-agent; do install -m 755 /var/backups/panel/$b.old /usr/local/bin/$b; done
  systemctl restart panel-agent panel
  journalctl -u panel -n 20 --no-pager
  false
fi
set -a; . /etc/panel/panel.env; set +a
MADE=""
if [ "$(runuser -u postgres -- psql -tA panel -c "select count(*) from users where role='admin'")" = 0 ]; then
  [ -n "$PW" ] || { PW=$(openssl rand -base64 24 | tr -d '+/=' | head -c 20); MADE=1; }
  runuser -u panel -- /usr/local/bin/paneld create-admin "${ADMIN:-owner}" "$EMAIL" <<<"$PW"
fi
if [ -n "$UPDATE" ]; then
  systemctl start panel-images || true
  runuser -u panel -- /usr/local/bin/paneld reapply >&3
fi

step "${LAPTOP:+Laptop mode, skipping: }Getting a trusted certificate for the panel"
if [ -n "$LAPTOP" ]; then CERT="The browser shows a certificate warning. That is normal on a laptop."
else CERT=$(/usr/local/sbin/panel-https 2>&1 | tail -n 1) || true; fi
echo "$CERT"
touch /etc/panel/installed
trap - ERR
{
  echo
  echo "Done in $((SECONDS/60)) min $((SECONDS%60)) s."
  echo
  echo "  Panel      https://$HOST:8443/"
  [ -n "$UPDATE" ] || echo "  Username   $ADMIN"
  [ -z "$MADE" ] || echo "  Password   $PW   (shown once, save it now)"
  [ -n "$LAPTOP" ] || echo "  Name servers for your domains: $NS, both pointing to $IPV4"
  echo
  echo "$CERT"
  [ -z "$SSHNOTE" ] || echo "$SSHNOTE"
  systemctl is-active -q panel-images || [ "$(systemctl show panel-images -p Result --value)" = success ] || echo "Some website software did not download. Run: systemctl restart panel-images"
  [ "$(systemctl show panel-images -p ActiveState --value)" != activating ] || echo "The software for websites is still downloading in the background. You can sign in now; the first website may wait for it."
} >&3
