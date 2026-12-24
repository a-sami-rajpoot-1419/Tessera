#!/usr/bin/env bash
# Prepares an Ubuntu 24.04 server for the relayers, and installs their settings and keys. Run
# it again after changing compose.yml, deployments/testnet.json or a file in deploy/relayers/.
#
#   scripts/deploy/server-setup.sh ubuntu@<address>
#
# It starts nothing: the first deployment does. Needs SSH access with sudo, and the files
# network.env, testnet-operator-a.env and testnet-operator-b.env in deploy/relayers/.
# SSH_OPTS adds options to every ssh call.
set -euo pipefail
cd "$(dirname "$0")/../.."
HOST=${1:?usage: server-setup.sh user@host}
IMAGE_REPO=${IMAGE_REPO:-ghcr.io/a-sami-rajpoot-1419/tessera-relayer}
KEY=.secrets/deploy/relayers_ed25519
ENV_FILES=(network.env testnet-operator-a.env testnet-operator-b.env)
read -ra OPTS <<<"${SSH_OPTS:-}"
# shellcheck disable=SC2029 # arguments are meant to expand here
remote() { ssh "${OPTS[@]}" "$HOST" "$@"; }

for f in "${ENV_FILES[@]}"; do
  [ -s "deploy/relayers/$f" ] || { echo "deploy/relayers/$f is missing" >&2; exit 1; }
done
grep -qE '^TESSERA_REPORT_URL=https://' deploy/relayers/network.env ||
  echo "note: TESSERA_REPORT_URL is empty, so the website will not list the operators" >&2

# This key can only ask for a deployment (deploy/server/deploy). It goes to GitHub's secrets.
mkdir -p "$(dirname "$KEY")" && chmod 700 .secrets "$(dirname "$KEY")"
[ -f "$KEY" ] || ssh-keygen -q -t ed25519 -N '' -C tessera-deploy -f "$KEY"

echo "── packages, account and SSH"
remote "sudo IMAGE_REPO='$IMAGE_REPO' DEPLOY_KEY='$(cat "$KEY.pub")' bash -s" <<'REMOTE'
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq docker.io docker-compose-v2 curl unattended-upgrades >/dev/null
systemctl enable --now docker >/dev/null 2>&1
printf 'APT::Periodic::Update-Package-Lists "1";\nAPT::Periodic::Unattended-Upgrade "1";\n' >/etc/apt/apt.conf.d/20auto-upgrades

id tessera-deploy >/dev/null 2>&1 || useradd --create-home --shell /bin/bash tessera-deploy
usermod -aG docker tessera-deploy
install -d -m 700 -o tessera-deploy -g tessera-deploy /opt/tessera /home/tessera-deploy/.ssh
echo "restrict,command=\"/usr/local/bin/tessera-deploy\" $DEPLOY_KEY" >/home/tessera-deploy/.ssh/authorized_keys
chown tessera-deploy:tessera-deploy /home/tessera-deploy/.ssh/authorized_keys
chmod 600 /home/tessera-deploy/.ssh/authorized_keys
echo "$IMAGE_REPO" >/opt/tessera/image-repo

# Keys only. The file name sorts before the image's own, and sshd keeps the first value.
cat >/etc/ssh/sshd_config.d/00-tessera.conf <<'SSHD'
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
X11Forwarding no
MaxAuthTries 3
SSHD
sshd -t
systemctl reload ssh
REMOTE

echo "── settings and keys"
tar -c --owner=0 --group=0 --mode='u=rw,go=' deploy/relayers/compose.yml deployments/testnet.json \
  "${ENV_FILES[@]/#/deploy/relayers/}" | remote "sudo tar -x --no-same-permissions -C /opt/tessera -f - &&
  sudo chown -R tessera-deploy:tessera-deploy /opt/tessera &&
  sudo find /opt/tessera -type d -exec chmod 700 {} + &&
  sudo find /opt/tessera -type f -exec chmod 600 {} + &&
  sudo chmod 755 /opt/tessera/deployments && sudo chmod 644 /opt/tessera/deployments/testnet.json"
remote "sudo install -m 755 -o root -g root /dev/stdin /usr/local/bin/tessera-deploy" <deploy/server/deploy

# Read over the connection already trusted, so GitHub can recognise the server.
ADDRESS=${HOST#*@}
echo "$ADDRESS $(remote cat /etc/ssh/ssh_host_ed25519_key.pub | cut -d' ' -f1,2)" >.secrets/deploy/known_hosts
echo "$ADDRESS" >.secrets/deploy/host
remote "sudo docker --version; free -m | sed -n 2p; df -h / | tail -1"
echo "ready. Next: scripts/deploy/github-setup.sh relayers"
