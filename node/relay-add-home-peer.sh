#!/usr/bin/env bash
# relay-add-home-peer.sh PARAM_PREFIX REGION
#
# Adds the home node as the relay's only peer. Runs as root on the relay,
# sent there by scripts/ssm-run. Safe to run again (replaces the peer).
set -euo pipefail
prefix=$1 region=$2

home_key=$(/snap/bin/aws ssm get-parameter --region "$region" --name "$prefix/home-public-key" --query Parameter.Value --output text)
[[ $home_key != pending ]] || { echo "the home node hasn't published its key yet" >&2; exit 1; }

# Keep the [Interface] part, replace any peer.
sed -i '/^\[Peer\]/,$d' /etc/wireguard/wg0.conf
cat >>/etc/wireguard/wg0.conf <<CONF
[Peer]
PublicKey = $home_key
AllowedIPs = 10.8.0.2/32
CONF

systemctl restart wg-quick@wg0
echo "peer added: $home_key"
