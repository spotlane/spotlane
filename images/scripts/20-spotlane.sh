#!/usr/bin/env bash
set -euo pipefail

echo "${SPOTLANE_SHA256}  /tmp/spotlane" | sha256sum --check --strict -
install -o root -g root -m 0755 /tmp/spotlane /usr/local/bin/spotlane
rm -f /tmp/spotlane
/usr/local/bin/spotlane version

if ! id runner >/dev/null 2>&1; then
  useradd --create-home --home-dir /home/runner --shell /bin/bash --user-group runner
fi
passwd --lock runner
rm -f /home/runner/.bash_logout
chmod 0750 /home/runner

rm -f /etc/sudoers.d/runner
if [ "${RUNNER_SUDO}" = "true" ]; then
  printf 'runner ALL=(ALL) NOPASSWD:ALL\nDefaults:runner env_keep += "DEBIAN_FRONTEND"\n' >/etc/sudoers.d/runner
  chmod 0440 /etc/sudoers.d/runner
  visudo -cf /etc/sudoers.d/runner
fi

install -d -o root -g root -m 0755 /var/lib/spotlane /etc/spotlane /var/cache/spotlane
install -d -o runner -g runner -m 0755 /var/lib/spotlane/work
install -d -o root -g root -m 0755 /var/cache/spotlane/runner

install -d -m 0755 /etc/ssh/sshd_config.d
cat >/etc/ssh/sshd_config.d/60-spotlane.conf <<'EOF'
PermitRootLogin no
PasswordAuthentication no
KbdInteractiveAuthentication no
DenyUsers runner
EOF
install -d -m 0755 /run/sshd
sshd -t

install -d -m 0755 /etc/systemd/journald.conf.d
cat >/etc/systemd/journald.conf.d/60-spotlane.conf <<'EOF'
[Journal]
Storage=volatile
RuntimeMaxUse=64M
EOF
