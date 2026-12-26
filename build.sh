#!/bin/bash
# Copyright (C) 2026 Marwan Shokry
# SPDX-License-Identifier: AGPL-3.0-only. Additional terms: see NOTICE
#
# Builds release/hosting-panel-install.sh, one file that holds the installer and
# both programs. Needs Go 1.27+ and Node 22+. "./build.sh go" skips the screens.
set -euo pipefail
cd "$(dirname "$0")"
if [ "${1:-}" != go ]; then (cd web && npm ci --silent && npm run build); rm -rf cmd/paneld/dist; cp -r web/dist cmd/paneld/dist; fi
# the panel shows these under About
cp LICENSE cmd/paneld/dist/license.txt; cp NOTICE cmd/paneld/dist/notice.txt; cp THIRD-PARTY.txt cmd/paneld/dist/third-party.txt
rm -rf release/files release/files.tgz; mkdir -p release/files
V=$(cat VERSION)
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$V" -o release/files/paneld ./cmd/paneld
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o release/files/panel-agent ./cmd/agent
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o release/files/panel-sftp ./cmd/sftp
cp LICENSE NOTICE THIRD-PARTY.txt deploy/install.sh deploy/panel-https deploy/panel deploy/images/panel-images deploy/images/Containerfile.php deploy/images/wp-cli.phar deploy/images/redis-cache.tgz release/files/
tar czf release/files.tgz -C release/files .
SUM=$(sha256sum release/files.tgz | cut -d' ' -f1)
cat > release/hosting-panel-install.sh <<X
#!/bin/bash
# Hosting panel for Ubuntu 26.04 (CHM). Run: sudo bash hosting-panel-install.sh
main() {
  set -euo pipefail
  [ -f "\$0" ] && grep -qa '^main "\\\$@"; exit\$' "\$0" || { echo "Download this file first, then run: sudo bash hosting-panel-install.sh"; exit 1; }
  local dir; dir=\$(mktemp -d)
  trap "rm -rf '\$dir'" EXIT
  tail -n +\$((\$(grep -an '^main "\\\$@"; exit\$' "\$0" | head -n 1 | cut -d: -f1) + 1)) "\$0" > "\$dir/files.tgz"
  echo "$SUM  \$dir/files.tgz" | sha256sum -c --quiet || { echo "This file is damaged. Download it again."; exit 1; }
  tar xzf "\$dir/files.tgz" -C "\$dir"
  bash "\$dir/install.sh" "\$@"
}
main "\$@"; exit
X
cat release/files.tgz >> release/hosting-panel-install.sh
rm release/files.tgz
ls -lh release/hosting-panel-install.sh
