#!/usr/bin/env bash
# home-otel.sh CONFIG_BASE64
#
# Installs the OpenTelemetry collector (contrib build) on the ThinkCentre
# and runs it with node/otelcol-home.yaml, sent base64-encoded as the
# argument. Runs as root, sent there by scripts/ssm-run:
#
#   scripts/ssm-run mi-... node/home-otel.sh "$(base64 < node/otelcol-home.yaml)"
#
# Safe to run again (that's also how the config is updated).
#
# AWS credentials: the node has no access keys of its own. The SSM agent
# keeps short-lived credentials for its hybrid role in
# /root/.aws/credentials and replaces them before they expire. An SDK
# reading that file directly would cache the first ones forever, so the
# collector gets them through a credential_process helper instead, which
# hands them out with an expiry of a few minutes: the SDK asks again, and
# picks up each rotation.
set -euo pipefail
config_b64=$1
version=0.167.0
deb=otelcol-contrib_${version}_linux_amd64.deb
url=https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/v${version}

if [[ $(dpkg-query -W -f='${Version}' otelcol-contrib 2>/dev/null || true) != "$version" ]]; then
  tmp=$(mktemp -d)
  curl -fsSL -o "$tmp/$deb" "$url/$deb"
  want=$(curl -fsSL "$url/$deb.sha256" | awk '{print $1}')
  echo "$want  $tmp/$deb" | sha256sum -c --quiet
  dpkg -i "$tmp/$deb" >/dev/null
  rm -rf "$tmp"
fi

# The helper: the SSM agent's current credentials, in credential_process
# form, valid for 5 minutes as far as the SDK knows.
cat >/usr/local/bin/hmg-ssm-credentials <<'HELPER'
#!/usr/bin/env bash
set -euo pipefail
awk -F' *= *' -v expiry="$(date -u -d '+5 min' +%FT%TZ)" '
  /^\[/ { section = $0 }
  section == "[default]" && $1 == "aws_access_key_id"     { id = $2 }
  section == "[default]" && $1 == "aws_secret_access_key" { secret = $2 }
  section == "[default]" && $1 == "aws_session_token"     { token = $2 }
  END {
    if (id == "" || secret == "") exit 1
    printf "{\"Version\":1,\"AccessKeyId\":\"%s\",\"SecretAccessKey\":\"%s\",\"SessionToken\":\"%s\",\"Expiration\":\"%s\"}\n", id, secret, token, expiry
  }' /root/.aws/credentials
HELPER
chmod 700 /usr/local/bin/hmg-ssm-credentials

mkdir -p /etc/hmg
cat >/etc/hmg/aws-config <<'CFG'
[profile otel]
region = us-east-1
credential_process = /usr/local/bin/hmg-ssm-credentials
CFG

base64 -d <<<"$config_b64" >/etc/otelcol-contrib/config.yaml

# Root, to run the helper that reads the agent's credentials file (and
# hostmetrics reads /proc either way). The collector listens on no port.
mkdir -p /etc/systemd/system/otelcol-contrib.service.d
cat >/etc/systemd/system/otelcol-contrib.service.d/hmg.conf <<'UNIT'
[Service]
User=root
Group=root
Environment=AWS_CONFIG_FILE=/etc/hmg/aws-config
Environment=AWS_PROFILE=otel
Environment=AWS_SDK_LOAD_CONFIG=1
UNIT

systemctl daemon-reload
systemctl enable --now otelcol-contrib >/dev/null 2>&1
systemctl restart otelcol-contrib
sleep 5
echo "otelcol-contrib $version on $(hostname): $(systemctl is-active otelcol-contrib)"
journalctl -u otelcol-contrib --since -1min --no-pager -o cat | grep -iE 'error|warn' | tail -5 || true
