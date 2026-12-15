#!/usr/bin/env bash
# home-firewall.sh VPC_CIDR HOME_LAN_CIDR
#
# Lets Ollama answer on the WireGuard tunnel, and only there. Runs as root
# on the ThinkCentre, sent there by scripts/ssm-run. Safe to run again.
#
#   Ollama   listens on every interface (so it can answer on wg0), but ufw
#            lets port 11434 in only on wg0, from the relay and the VPC
#   SSH      only from the home LAN; away from home, SSH rides over SSM,
#            which arrives on localhost and needs no open port
#   all else denied inbound, IPv4 and IPv6 (the node has public IPv6
#            addresses, so this matters)
#
# Systems Manager keeps working whatever ufw does: its agent dials out.
set -euo pipefail
vpc_cidr=$1 lan_cidr=$2

mkdir -p /etc/systemd/system/ollama.service.d
cat >/etc/systemd/system/ollama.service.d/listen.conf <<CONF
[Service]
Environment=OLLAMA_HOST=0.0.0.0:11434
CONF

export DEBIAN_FRONTEND=noninteractive
command -v ufw >/dev/null || { apt-get update -qq; apt-get install -y -qq ufw >/dev/null; }

# Rules first, then enable, so there is no moment without the SSH rule.
ufw --force reset >/dev/null
ufw default deny incoming >/dev/null
ufw default allow outgoing >/dev/null
ufw allow from "$lan_cidr" to any port 22 proto tcp comment 'SSH from the home LAN' >/dev/null
ufw allow in on wg0 from 10.8.0.1 to any port 11434 proto tcp comment 'Ollama from the relay' >/dev/null
ufw allow in on wg0 from "$vpc_cidr" to any port 11434 proto tcp comment 'Ollama from the gateway' >/dev/null
ufw --force enable >/dev/null

systemctl daemon-reload
systemctl restart ollama
sleep 2
ufw status verbose | sed -n '1,4p;/^To/,$p'
echo "ollama: $(systemctl is-active ollama), listening on $(ss -ltn 'sport = :11434' | awk 'NR==2{print $4}')"
