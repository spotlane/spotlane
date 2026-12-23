#!/bin/bash
set -euo pipefail

: "${VAULT:?}"

tries=10

exists() {
  local name=$1 out i
  for ((i = 1; i <= tries; i++)); do
    if out=$(az keyvault secret show --vault-name "$VAULT" --name "$name" --query id --output tsv 2>&1); then
      return 0
    fi
    if grep -q 'SecretNotFound' <<<"$out"; then
      return 1
    fi
    sleep 30
  done
  echo "cannot read secret $name: $out" >&2
  exit 1
}

put() {
  local name=$1 value=$2 f i
  f=$(mktemp)
  printf '%s' "$value" >"$f"
  for ((i = 1; i <= tries; i++)); do
    if az keyvault secret set --vault-name "$VAULT" --name "$name" --file "$f" --encoding utf-8 \
      --content-type 'text/plain; charset=utf-8' --output none 2>/dev/null; then
      rm -f "$f"
      echo "set $name"
      return 0
    fi
    sleep 30
  done
  rm -f "$f"
  echo "cannot set secret $name" >&2
  exit 1
}

ensure_random() {
  if ! exists "$1"; then
    put "$1" "$(head -c 48 /dev/urandom | base64 | tr -d '\n')"
  fi
}

ensure_value() {
  if [[ -n "$2" ]]; then
    put "$1" "$2"
  elif ! exists "$1"; then
    put "$1" "REPLACE_ME"
  fi
}

if [[ "${GENERATE_KEYS:-true}" == "true" ]]; then
  ensure_random token-2dkey
  ensure_random internal-2dkey
  ensure_random auth-2fadmin-2dtoken
  ensure_random auth-2fsession-2dkeys
fi

if [[ "${OIDC_CLIENT_SECRET_ENABLED:-false}" == "true" ]]; then
  ensure_value auth-2foidc-2dclient-2dsecret "${OIDC_CLIENT_SECRET:-}"
fi

if [[ "${GITHUB_ENABLED:-false}" == "true" ]]; then
  ensure_value github-2fprivate-2dkey "${GITHUB_PRIVATE_KEY:-}"
  ensure_value github-2fwebhook-2dsecret "${GITHUB_WEBHOOK_SECRET:-}"
fi

if [[ "${GITLAB_ENABLED:-false}" == "true" ]]; then
  ensure_value gitlab-2fapi-2dtoken "${GITLAB_API_TOKEN:-}"
  ensure_value gitlab-2fwebhook-2dsecret "${GITLAB_WEBHOOK_SECRET:-}"
fi

if [[ "${BUILDKITE_ENABLED:-false}" == "true" ]]; then
  ensure_value buildkite-2fwebhook-2dsecret "${BUILDKITE_WEBHOOK_SECRET:-}"
  ensure_value buildkite-2fagent-2dtoken "${BUILDKITE_AGENT_TOKEN:-}"
  ensure_value buildkite-2fapi-2dtoken "${BUILDKITE_API_TOKEN:-}"
fi

if [[ "${OTLP_HEADERS_ENABLED:-false}" == "true" ]]; then
  ensure_value telemetry-2fotlp-2dheaders "${OTLP_HEADERS:-}"
fi

if [[ "${ALERTS_SLACK_WEBHOOK_URL_ENABLED:-false}" == "true" ]]; then
  ensure_value alerts-2fslack-2dwebhook-2durl "${ALERTS_SLACK_WEBHOOK_URL:-}"
fi

if [[ "${ALERTS_WEBHOOK_SIGNING_SECRET_ENABLED:-false}" == "true" ]]; then
  ensure_value alerts-2fwebhook-2dsigning-2dsecret "${ALERTS_WEBHOOK_SIGNING_SECRET:-}"
fi

if [[ "${ALERTS_SMTP_PASSWORD_ENABLED:-false}" == "true" ]]; then
  ensure_value alerts-2fsmtp-2dpassword "${ALERTS_SMTP_PASSWORD:-}"
fi

echo '{}' >"$AZ_SCRIPTS_OUTPUT_PATH"
