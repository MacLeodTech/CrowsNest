#!/usr/bin/env bash
# Keep LAN (macvlan) game containers away from this host. Run as root, after reading it:
#   sudo bash lan-firewall.sh 10.0.1.17            add rules for that address and keep them across reboots
#   sudo bash lan-firewall.sh --remove 10.0.1.17   take them away again
#   sudo bash lan-firewall.sh --list               the addresses it protects
#
# Why: a macvlan container is a peer on your LAN. The host answers for all of its addresses and (with a macvlan-shim
# interface) can be reached from such a container, so without these rules a compromised game container could reach
# this host's SSH, file shares, other services and published Docker ports. This protects the HOST. It does not
# protect other LAN devices (router, NAS): filter the address on the router too if it lets you.
#
# Per address it adds: accept replies to connections the host opened, drop everything else addressed to the host
# (INPUT), and drop what the host would forward (DOCKER-USER). It is safe to run again. The addresses are kept in
# /etc/crowsnest/lan-firewall.addrs and re-applied at boot by crowsnest-lan-firewall.service (after Docker starts).
# ufw or firewalld in front of iptables are not managed here.
set -euo pipefail

IPT=${IPTABLES:-iptables}
CONF_DIR=${CROWSNEST_FW_DIR:-/etc/crowsnest}
UNIT_DIR=${SYSTEMD_DIR:-/etc/systemd/system}
SYSTEMCTL=${SYSTEMCTL:-systemctl}
LIB=${CROWSNEST_FW_LIB:-/usr/local/lib/crowsnest}
LIST=$CONF_DIR/lan-firewall.addrs
UNIT=crowsnest-lan-firewall.service

die() { echo "lan-firewall: $*" >&2; exit 2; }
valid() { [[ $1 =~ ^([0-9]{1,3}\.){3}[0-9]{1,3}$ ]] && ! [[ $1 =~ (^|\.)(25[6-9]|2[6-9][0-9]|[3-9][0-9][0-9])(\.|$) ]]; }

add_rules() {
  local a=$1
  $IPT -C INPUT -s "$a" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT 2>/dev/null ||
    $IPT -I INPUT -s "$a" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
  $IPT -C INPUT -s "$a" -j DROP 2>/dev/null || $IPT -I INPUT 2 -s "$a" -j DROP
  $IPT -C DOCKER-USER -s "$a" -j DROP 2>/dev/null || $IPT -I DOCKER-USER -s "$a" -j DROP
}

del_rules() {
  local a=$1
  while $IPT -C INPUT -s "$a" -j DROP 2>/dev/null; do $IPT -D INPUT -s "$a" -j DROP; done
  while $IPT -C INPUT -s "$a" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT 2>/dev/null; do
    $IPT -D INPUT -s "$a" -m conntrack --ctstate ESTABLISHED,RELATED -j ACCEPT
  done
  while $IPT -C DOCKER-USER -s "$a" -j DROP 2>/dev/null; do $IPT -D DOCKER-USER -s "$a" -j DROP; done
}

addrs() { [ -f "$LIST" ] && grep -E '^[0-9.]+$' "$LIST" || true; }

install_unit() {
  mkdir -p "$LIB" "$UNIT_DIR"
  cp "$0" "$LIB/lan-firewall.sh"
  chmod 0755 "$LIB/lan-firewall.sh"
  cat > "$UNIT_DIR/$UNIT" <<UNITEOF
[Unit]
Description=Keep LAN game containers away from this host
After=docker.service network-online.target
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/usr/bin/env bash $LIB/lan-firewall.sh --apply-only

[Install]
WantedBy=multi-user.target
UNITEOF
  $SYSTEMCTL daemon-reload
  $SYSTEMCTL enable "$UNIT"
}

mode=add
case "${1:-}" in
  --apply-only) mode=apply; shift ;;
  --remove) mode=remove; shift ;;
  --list) addrs; exit 0 ;;
  -h|--help|"") sed -n '2,17p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
esac

if [ "$mode" = apply ]; then
  for a in $(addrs); do add_rules "$a"; done
  exit 0
fi

[ $# -gt 0 ] || die "give at least one IPv4 address"
for a in "$@"; do valid "$a" || die "'$a' is not an IPv4 address"; done
mkdir -p "$CONF_DIR"
touch "$LIST"

if [ "$mode" = add ]; then
  for a in "$@"; do
    add_rules "$a"
    grep -qxF "$a" "$LIST" || echo "$a" >> "$LIST"
  done
  install_unit
  echo "Rules applied and kept across reboots ($UNIT). Protected addresses:"
  addrs
  first=$1
  echo "Check from inside the container once it is up (should print blocked):"
  echo "  docker exec <game> bash -c 'timeout 3 bash -c \"echo > /dev/tcp/<this host's LAN address>/22\" && echo REACHABLE || echo blocked'  # source address $first"
else
  for a in "$@"; do
    del_rules "$a"
    grep -vxF "$a" "$LIST" > "$LIST.new" || true
    mv "$LIST.new" "$LIST"
  done
  if [ -z "$(addrs)" ] && [ -f "$UNIT_DIR/$UNIT" ]; then
    $SYSTEMCTL disable "$UNIT" || true
    rm -f "$UNIT_DIR/$UNIT" "$LIB/lan-firewall.sh"
    $SYSTEMCTL daemon-reload
  fi
  echo "Removed. Protected addresses now:"
  addrs
fi
