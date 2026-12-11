#!/usr/bin/env bash
# Arta Smart DNS installer: central (Iran) or exit node, plus post-install tests.
# Tested on Ubuntu 22.04/24.04. Run as root from the unpacked release directory.
set -euo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
VERSION="2.2.0"

usage() {
  cat <<'EOF'
Usage:
  ./install-arta.sh central [--ip PUBLIC_IP] [--email ops@example.com] [--web-port 8080] [--no-firewall] [--force]
  ./install-arta.sh exit    --central https://dns.example.com:8080 --token ENROLL_TOKEN [--no-firewall]
  ./install-arta.sh test    [central|exit|e2e] [options]   # runs arta-test.sh
  ./install-arta.sh reset-admin                            # root-only password reset, prints the new password

Central bootstraps with tls.domain empty and the relay on, so the panel is reachable
on 127.0.0.1:8080 (SSH tunnel) and port 80 can answer the first ACME challenge.
After issuing the certificate in the panel, set sniproxy.enabled=false and restart.
EOF
}

die() { echo "ERROR: $*" >&2; exit 1; }
need_root() { [ "$(id -u)" -eq 0 ] || die "run as root (sudo)"; }
have() { command -v "$1" >/dev/null 2>&1; }

apt_deps() {
  if have curl && have dig; then return 0; fi
  if have apt-get; then
    echo "[*] installing curl/dnsutils/ca-certificates"
    DEBIAN_FRONTEND=noninteractive apt-get update -qq
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl dnsutils ca-certificates
  else
    die "install curl and dig (dnsutils) first"
  fi
}

detect_ip() {
  curl -4 -fsS --max-time 8 https://api.ipify.org 2>/dev/null || true
}

free_port_53() {
  if ss -lunpt 2>/dev/null | grep -qE ':(53)\b'; then
    echo "[*] port 53 is busy; disabling systemd-resolved stub"
    systemctl disable --now systemd-resolved >/dev/null 2>&1 || true
    if [ -L /etc/resolv.conf ] || grep -q '127.0.0.53' /etc/resolv.conf 2>/dev/null; then
      cp -a /etc/resolv.conf /etc/resolv.conf.arta.bak 2>/dev/null || true
      rm -f /etc/resolv.conf
      printf 'nameserver 1.1.1.1\nnameserver 8.8.8.8\n' > /etc/resolv.conf
    fi
    sleep 1
  fi
  if ss -lunpt 2>/dev/null | grep -qE ':(53)\b'; then
    die "port 53 is still in use; stop the other resolver and rerun"
  fi
}

firewall_central() {
  local port="$1"
  if ! have ufw; then
    echo "[!] ufw not found; open 53/udp,53/tcp,80/tcp,${port}/tcp manually"; return 0
  fi
  if ! ufw status 2>/dev/null | grep -q 'Status: active'; then
    echo "[!] ufw is inactive; not enabling it automatically. Rules to add:"
    echo "    ufw allow 53/udp; ufw allow 53/tcp; ufw allow 80/tcp; ufw allow ${port}/tcp"
    return 0
  fi
  ufw allow 53/udp >/dev/null; ufw allow 53/tcp >/dev/null
  ufw allow 80/tcp >/dev/null; ufw allow "${port}/tcp" >/dev/null
  echo "[*] ufw rules added for 53, 80 and ${port}"
}

firewall_exit() {
  have ufw || { echo "[!] ufw not found; open 80,443,5222,5223,2099,8393 tcp manually"; return 0; }
  if ! ufw status 2>/dev/null | grep -q 'Status: active'; then
    echo "[!] ufw inactive; rules to add: 80,443,5222,5223,2099,8393 tcp"; return 0
  fi
  for p in 80 443 5222 5223 2099 8393; do ufw allow "${p}/tcp" >/dev/null; done
  echo "[*] ufw rules added for relay ports"
}

install_central() {
  need_root; apt_deps
  local ip="" email="" port="8080" fw=1 force=0
  while [ $# -gt 0 ]; do
    case "$1" in
      --ip) ip="$2"; shift 2;;
      --email) email="$2"; shift 2;;
      --web-port) port="$2"; shift 2;;
      --no-firewall) fw=0; shift;;
      --force) force=1; shift;;
      -h|--help) usage; exit 0;;
      *) die "unknown option: $1"
    esac
  done
  [ -x "$SCRIPT_DIR/hyperdns" ] || die "hyperdns binary not found next to this script"
  if [ -e /opt/arta/data/data.db ] && [ "$force" -ne 1 ]; then
    die "/opt/arta already has a database; rerun with --force to replace the config (data is preserved)"
  fi
  [ -n "$ip" ] || ip=$(detect_ip)
  [ -n "$ip" ] || die "could not detect the public IP; pass --ip"
  echo "[*] installing central on public IP $ip, panel port $port"

  install -d -m 0700 /opt/arta /opt/arta/data /opt/arta/certs
  install -m 0755 "$SCRIPT_DIR/hyperdns" /opt/arta/hyperdns
  install -m 0755 "$SCRIPT_DIR/arta-test.sh" /opt/arta/arta-test.sh 2>/dev/null || true
  if [ -f /opt/arta/config.json ]; then cp -a /opt/arta/config.json "/opt/arta/config.json.bak.$(date +%s)"; fi

  cat > /opt/arta/config.json <<EOF
{
  "server": {
    "public_ip": "${ip}",
    "bind_host": "0.0.0.0",
    "web_port": ${port},
    "admin_username": "admin",
    "admin_password": "CHANGE-ME-BEFORE-FIRST-RUN",
    "api_key": "",
    "api_bind": "127.0.0.1",
    "metrics_port": 9090,
    "metrics_bind": "127.0.0.1"
  },
  "dns": {
    "enabled": true, "port": 53, "dot_port": 853, "doh_port": 8443,
    "upstreams": ["1.1.1.1:53", "8.8.8.8:53"], "cache_size": 20000
  },
  "sniproxy": {
    "enabled": true, "http_port": 80, "https_port": 443,
    "game_chat_tls_port": 5223, "game_chat_xmpp_port": 5222,
    "riot_rtm_port": 2099, "riot_patcher_port": 8393,
    "timeout": 120000000000, "enable_fragmentation": true,
    "fragment_size": 2, "fragment_delay_ms": 5,
    "max_conns_per_ip": 64, "conn_rate_per_ip": 30
  },
  "tls": {
    "auto_cert": true, "domain": "", "email": "${email}",
    "cert_file": "/opt/arta/certs/cert.pem", "key_file": "/opt/arta/certs/key.pem"
  },
  "access": { "allow_all": false, "rate_limit_qps": 200 }
}
EOF
  chmod 600 /opt/arta/config.json

  cat > /etc/systemd/system/arta-dns.service <<'EOF'
[Unit]
Description=Arta Smart DNS central
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=/opt/arta
ExecStart=/opt/arta/hyperdns -daemon -config /opt/arta/config.json -db /opt/arta/data/data.db -key /opt/arta/data/master.key
Restart=always
RestartSec=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  systemctl stop arta-dns >/dev/null 2>&1 || true
  free_port_53
  systemctl daemon-reload
  systemctl enable --now arta-dns

  local ok=0
  for _ in $(seq 1 30); do
    if curl -fsS --max-time 2 "http://127.0.0.1:${port}/healthz" >/dev/null 2>&1 || \
       curl -fksS --max-time 2 "https://127.0.0.1:${port}/healthz" >/dev/null 2>&1; then ok=1; break; fi
    sleep 1
  done
  [ "$ok" -eq 1 ] || { journalctl -u arta-dns -n 60 --no-pager; die "panel did not become healthy"; }
  if [ "$fw" -eq 1 ]; then firewall_central "$port"; fi

  echo
  echo "============================================================"
  echo " Central installed. Panel (local only for now):"
  echo "   ssh -L ${port}:127.0.0.1:${port} root@${ip}"
  echo "   http://127.0.0.1:${port}/<admin-path>/dash/"
  echo
  local admin_path first_pass
  admin_path=$(journalctl -u arta-dns -o cat --no-pager 2>/dev/null | grep -oE '/[0-9a-f]{16}/dash' | tail -1)
  first_pass=$(journalctl -u arta-dns -o cat --no-pager 2>/dev/null | grep -E 'password :' | tail -1 | awk '{print $NF}')
  echo " Admin path : ${admin_path:-NOT FOUND}"
  echo " First pass : ${first_pass:-NOT FOUND - run: sudo ./install-arta.sh reset-admin}"
  echo "============================================================"
  echo
  echo "Next: open the panel over the SSH tunnel, set the domain, issue the certificate,"
  echo "then set sniproxy.enabled=false in /opt/arta/config.json and restart."
  echo "Then create a node in /<admin>/nodes and install the exit agent."
  echo
  if [ -x "$SCRIPT_DIR/arta-test.sh" ]; then
    echo "[*] running local smoke test"
    "$SCRIPT_DIR/arta-test.sh" central --web-port "$port" || true
  fi
}

install_exit() {
  need_root; apt_deps
  local central="" token="" fw=1
  while [ $# -gt 0 ]; do
    case "$1" in
      --central) central="$2"; shift 2;;
      --token) token="$2"; shift 2;;
      --no-firewall) fw=0; shift;;
      -h|--help) usage; exit 0;;
      *) die "unknown option: $1"
    esac
  done
  [ -n "$central" ] || die "--central is required"
  [ -n "$token" ] || die "--token is required"
  central="${central%/}"
  [ -x "$SCRIPT_DIR/arta-exit" ] || die "arta-exit binary not found next to this script"
  install -d -m 0700 /opt/arta-exit
  install -m 0755 "$SCRIPT_DIR/arta-exit" /opt/arta-exit/arta-exit
  install -m 0755 "$SCRIPT_DIR/arta-test.sh" /opt/arta-exit/arta-test.sh 2>/dev/null || true

  if [ ! -s /opt/arta-exit/state.json ]; then
    echo "[*] enrolling with the central resolver"
    install -d -m 0700 /var/lib/arta-exit
    "$SCRIPT_DIR/arta-exit" -central "$central" -token "$token" \
      -state /var/lib/arta-exit/state.json -bind 0.0.0.0 >/tmp/arta-exit-enroll.log 2>&1 &
    local pid=$!
    local ok=0
    for _ in $(seq 1 20); do
      if [ -s /var/lib/arta-exit/state.json ]; then ok=1; break; fi
      sleep 1
    done
    kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true
    [ "$ok" -eq 1 ] || { cat /tmp/arta-exit-enroll.log; die "enrollment failed"; }
    echo "[*] enrolled"
  fi

  cat > /etc/systemd/system/arta-exit.service <<EOF
[Unit]
Description=Arta exit node
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
User=root
WorkingDirectory=/opt/arta-exit
ExecStart=/opt/arta-exit/arta-exit -central ${central} -state /var/lib/arta-exit/state.json -bind 0.0.0.0
Restart=always
RestartSec=5

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
  systemctl enable --now arta-exit
  if [ "$fw" -eq 1 ]; then firewall_exit; fi
  sleep 2
  echo "[*] exit node ready: $(python3 -c 'import json;print(json.load(open("/var/lib/arta-exit/state.json"))["node_id"])' 2>/dev/null || echo unknown)"
  if [ -x "$SCRIPT_DIR/arta-test.sh" ]; then
    echo "[*] running exit smoke test"
    "$SCRIPT_DIR/arta-test.sh" exit || true
  fi
}

reset_admin() {
  need_root
  local sock=/run/hyperdns/control.sock
  [ -S "$sock" ] || die "control socket not found; run: sudo hdns (option 15) on the host"
  local pass
  pass=$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')
  [ ${#pass} -ge 16 ] || die "could not generate a password"
  if curl -fsS --unix-socket "$sock" -X POST http://localhost/v1/admin/reset \
      -H 'X-HyperDNS-Control-Version: v1' -H 'Content-Type: application/json' \
      -d "{\"username\":\"admin\",\"password\":\"$pass\"}" >/dev/null; then
    echo "admin password reset. New password (save it now):"
    echo "  $pass"
  else
    die "reset failed; run sudo hdns and choose the emergency admin reset"
  fi
}

case "${1:-}" in
  central) shift; install_central "$@" ;;
  exit) shift; install_exit "$@" ;;
  test) shift; exec "$SCRIPT_DIR/arta-test.sh" "$@" ;;
  reset-admin) shift; reset_admin "$@" ;;
  -h|--help|"") usage ;;
  *) die "unknown command: $1 (use central|exit|test)" ;;
esac

