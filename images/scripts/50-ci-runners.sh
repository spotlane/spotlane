#!/usr/bin/env bash
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive

apt_get() {
  apt-get -o DPkg::Lock::Timeout=600 -o Dpkg::Options::=--force-confdef -o Dpkg::Options::=--force-confold "$@"
}

buildkite_key_fpr=32A37959C2FA5C3C99EFBC32A79206696452D198

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

curl -fsSL --retry 5 \
  "https://s3.dualstack.us-east-1.amazonaws.com/gitlab-runner-downloads/v${GITLAB_RUNNER_VERSION}/binaries/gitlab-runner-linux-${SPOTLANE_DEB_ARCH}" \
  -o "$tmp/gitlab-runner"
echo "${GITLAB_RUNNER_SHA256}  $tmp/gitlab-runner" | sha256sum --check --strict -
install -o root -g root -m 0755 "$tmp/gitlab-runner" /usr/local/bin/gitlab-runner
gitlab-runner --version

curl -fsSL --retry 5 "https://keys.openpgp.org/vks/v1/by-fingerprint/${buildkite_key_fpr}" -o "$tmp/buildkite.asc"
got=$(GNUPGHOME="$tmp" gpg --show-keys --with-colons "$tmp/buildkite.asc" | awk -F: '$1 == "pub" { getline; print $10; exit }')
if [ "$got" != "$buildkite_key_fpr" ]; then
  echo "buildkite apt key fingerprint $got, want $buildkite_key_fpr" >&2
  exit 1
fi
GNUPGHOME="$tmp" gpg --batch --yes --dearmor -o /usr/share/keyrings/buildkite-agent-archive-keyring.gpg "$tmp/buildkite.asc"
chmod 0644 /usr/share/keyrings/buildkite-agent-archive-keyring.gpg
echo "deb [signed-by=/usr/share/keyrings/buildkite-agent-archive-keyring.gpg] https://apt.buildkite.com/buildkite-agent stable main" \
  >/etc/apt/sources.list.d/buildkite-agent.list
apt_get update
apt_get install -y --no-install-recommends "buildkite-agent=${BUILDKITE_AGENT_VERSION}"
systemctl disable --now buildkite-agent.service >/dev/null 2>&1 || true
cat >"$tmp/buildkite-agent.cfg" <<'EOF'
build-path="/var/lib/spotlane/work/buildkite/builds"
hooks-path="/etc/buildkite-agent/hooks"
plugins-path="/var/lib/spotlane/work/buildkite/plugins"
EOF
install -o root -g root -m 0644 "$tmp/buildkite-agent.cfg" /etc/buildkite-agent/buildkite-agent.cfg
buildkite-agent --version

if [ "${GITHUB_RUNNER_PREFETCH}" = "true" ]; then
  sum=$(printf '%s' "${GITHUB_RUNNER_SHA256}" | tr 'A-F' 'a-f')
  curl -fsSL --retry 5 \
    "https://github.com/actions/runner/releases/download/v${GITHUB_RUNNER_VERSION}/actions-runner-linux-${SPOTLANE_ARCH}-${GITHUB_RUNNER_VERSION}.tar.gz" \
    -o "$tmp/runner.tar.gz"
  echo "${sum}  $tmp/runner.tar.gz" | sha256sum --check --strict -
  install -o root -g root -m 0644 "$tmp/runner.tar.gz" "/var/cache/spotlane/runner/${sum}"
fi
