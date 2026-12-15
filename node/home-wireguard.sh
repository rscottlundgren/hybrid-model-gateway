#!/usr/bin/env bash
# home-wireguard.sh RELAY_ENDPOINT VPC_CIDR PARAM_PREFIX REGION
#
# Sets up the home node's end of the WireGuard tunnel. Runs as root on the
# ThinkCentre, sent there by scripts/ssm-run. Safe to run again.
#
# The node dials out to the relay and keeps the connection open with a
# keepalive, so the home router never needs an open port. It generates its
# own key pair; only the public key is published, to Parameter Store.
set -euo pipefail
relay=$1 vpc_cidr=$2 prefix=$3 region=$4

export DEBIAN_FRONTEND=noninteractive
# Quiet: SSM keeps only the first 24,000 characters of output.
command -v wg >/dev/null || { apt-get update -qq; apt-get install -y -qq wireguard-tools >/dev/null; }
command -v aws >/dev/null || snap install aws-cli --classic >/dev/null
aws=$(command -v aws || echo /snap/bin/aws)
# The SSM agent keeps this hybrid node's credentials here.
export AWS_SHARED_CREDENTIALS_FILE=/root/.aws/credentials

umask 077
mkdir -p /etc/wireguard
[[ -f /etc/wireguard/private.key ]] || wg genkey >/etc/wireguard/private.key
wg pubkey </etc/wireguard/private.key >/etc/wireguard/public.key

relay_key=$($aws ssm get-parameter --region "$region" --name "$prefix/relay-public-key" --query Parameter.Value --output text)
[[ $relay_key != pending ]] || { echo "the relay hasn't published its key yet" >&2; exit 1; }

# AllowedIPs: the relay's tunnel address and the VPC, so the gateway's
# tasks (routed through the relay) can reach this node, and nothing else.
cat >/etc/wireguard/wg0.conf <<CONF
[Interface]
Address = 10.8.0.2/24
PostUp = wg set %i private-key /etc/wireguard/private.key

[Peer]
PublicKey = $relay_key
Endpoint = $relay:51820
AllowedIPs = 10.8.0.1/32, $vpc_cidr
PersistentKeepalive = 25
CONF

systemctl enable wg-quick@wg0 >/dev/null 2>&1
systemctl restart wg-quick@wg0

$aws ssm put-parameter --region "$region" --name "$prefix/home-public-key" \
  --type String --overwrite --value "$(cat /etc/wireguard/public.key)" >/dev/null
echo "home end up: $(ip -4 -brief addr show wg0)"
echo "public key published: $(cat /etc/wireguard/public.key)"
