#!/bin/bash
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
#
# Runs once, inside the container. It installs the panel in laptop mode.
set -euo pipefail
mkdir -p /etc/panel /etc/containers
# Docker decides how many files and processes this container may open; the
# websites inside it cannot get more than that.
printf '[containers]\ndefault_ulimits=["nofile=%s:%s","nproc=%s:%s"]\n' "$(ulimit -Hn)" "$(ulimit -Hn)" "$(ulimit -Hu)" "$(ulimit -Hu)" | sed 's/unlimited/-1/g' > /etc/containers/containers.conf
# memory and processor limits for websites work when Docker lets this container manage them
systemd-run --wait -q -p MemoryMax=64M sh -c 'grep -qx 67108864 "/sys/fs/cgroup$(cut -d: -f3 /proc/self/cgroup)/memory.max"' || echo PANEL_TEST_NO_LIMITS=1 > /etc/panel/agent.env
if [ ! -s /root/login.txt ]; then
  umask 077
  P=$(head -c 200 /dev/urandom | tr -dc 'a-hjkmnp-zA-HJKMNP-Z2-9' | head -c 16)
  printf 'Panel      https://panel.localhost:8443\nUsername   owner\nPassword   %s\n' "$P" > /root/login.txt
  umask 022
fi
export PANEL_WEB_PORT=8080
PANEL_ADMIN_PASSWORD=$(sed -n 's/^Password *//p' /root/login.txt) bash /opt/hosting-panel-install.sh --laptop --host panel.localhost --web "${WEB:-nginx}" --admin owner --email owner@panel.localhost --yes
touch /etc/panel/docker-ready
echo "The hosting panel is ready."
