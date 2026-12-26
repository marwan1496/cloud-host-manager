# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE

# The whole hosting panel in one container, for trying it on a laptop.
# It is not for real customers: use the installer on a server for that.
FROM ubuntu:26.04
ENV container=docker
RUN apt-get update -qq \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq systemd systemd-sysv dbus ca-certificates curl iproute2 kmod >/dev/null \
 && rm -f /usr/sbin/policy-rc.d \
 && systemctl mask systemd-udevd.service systemd-udevd-kernel.socket systemd-udevd-control.socket systemd-modules-load.service getty.target console-getty.service systemd-networkd.service systemd-networkd-wait-online.service >/dev/null 2>&1 || true
COPY hosting-panel-install.sh /opt/hosting-panel-install.sh
COPY setup.sh /opt/setup.sh
COPY hosting-panel-setup.service /etc/systemd/system/hosting-panel-setup.service
RUN chmod 755 /opt/setup.sh && systemctl enable hosting-panel-setup.service
STOPSIGNAL SIGRTMIN+3
CMD ["/sbin/init"]
