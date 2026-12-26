---
name: Something does not work
about: A problem with installing or using the panel
labels: bug
---

**What happened, and what did you expect?**

**Steps to repeat it**

**Where it runs:** real server or Docker, provider, Nginx or Apache, panel version (Updates page)

**Log:** the last lines of `/var/log/panel-install.log` for the installer, or of `journalctl -u panel -u panel-agent` for the panel. Remove passwords, real domains and customer data.
