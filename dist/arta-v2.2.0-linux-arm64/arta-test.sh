#!/usr/bin/env bash
# Post-install checks for Arta Smart DNS. Run on the box that owns the role.
set -uo pipefail

SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
FAIL=0
ok()   { echo "  [ OK ] $*"; }
bad()  { echo "  [FAIL] $*"; FAIL=1; }
warn() { echo "  [WARN] $*"; }
need() { command -v "$1" >/dev/null 2>&1 || { echo "missing $1"; exit 2; }; }

usage() {
  cat <<'EOF'
Usage:
  arta-test.sh central [--web-port 8080]
  arta-test.sh exit
  arta-test.sh e2e [--url https://dns.example.com:8080] [--admin-path HEX] [--password PASS] [--client-ip IP] [--domain discord.com]

e2e needs the admin password (prompted when omitted) and at least one healthy node.
EOF
}

test_central() {
  local port=8080
  while [ $# -gt 0 ]; do case "$1" in --web-port) port="$2"; shift 2;; *) shift;; esac; done
  echo "== central =="
  systemctl is-active --quiet arta-dns && ok "arta-dns is active" || bad "arta-dns is not active"
  ss -lunpt 2>/dev/null | grep -qE ':(53)\b' && ok "DNS port 53 is listening" || bad "port 53 is not listening"
  ss -lntp 2>/dev/null | grep -qE ":(${port})\b" && ok "panel port ${port} is listening" || bad "panel port ${port} is not listening"
  local base="http://127.0.0.1:${port}"
  if curl -fsS --max-time 3 "$base/healthz" >/dev/null 2>&1; then
    ok "/healthz (http)"
  elif curl -fksS --max-time 3 "https://127.0.0.1:${port}/healthz" >/dev/null 2>&1; then
    ok "/healthz (https)"
  else
    bad "/healthz did not answer on ${port}"
  fi
  curl -fsS --max-time 3 "http://127.0.0.1:9090/metrics" | grep -q '^hyperdns_dns_queries_total' && ok "/metrics" || warn "/metrics not available (ok if metrics_port=0)"
  if need dig; then
    if dig +time=3 +tries=1 @127.0.0.1 example.com A 2>/dev/null | grep -q 'status:'; then
      ok "DNS answers (direct example.com)"
    else
      bad "DNS did not answer on 127.0.0.1:53"
    fi
  else
    warn "dig not installed"
  fi
}

test_exit() {
  echo "== exit agent =="
  systemctl is-active --quiet arta-exit && ok "arta-exit is active" || bad "arta-exit is not active"
  local state=/var/lib/arta-exit/state.json
  [ -s "$state" ] && ok "state file present" || { bad "state file missing"; return; }
  need python3 || { bad "python3 required"; return; }
  local node central token ports
  node=$(python3 -c 'import json;print(json.load(open("'"$state"'"))["node_id"])' 2>/dev/null) || node=""
  central=$(python3 -c 'import json;print(json.load(open("'"$state"'"))["central"])' 2>/dev/null) || central=""
  token=$(python3 -c 'import json;print(json.load(open("'"$state"'"))["agent_token"])' 2>/dev/null) || token=""
  [ -n "$node" ] && ok "enrolled as $node" || bad "state has no node_id"
  if [ -n "$central" ] && [ -n "$token" ]; then
    if curl -fsS --max-time 5 -H "Authorization: Bearer $token" "${central%/}/agent/v1/snapshot" -o /tmp/arta-snapshot.json; then
      ok "control plane reachable (snapshot)"
      ports=$(python3 -c 'import json;print(" ".join(map(str,json.load(open("/tmp/arta-snapshot.json"))["relay"]["ports"])))' 2>/dev/null) || ports=""
      for p in $ports; do
        ss -lntp 2>/dev/null | grep -qE ":(${p})\b" && ok "relay port ${p} listening" || bad "relay port ${p} not listening"
      done
    else
      bad "cannot fetch snapshot from $central"
    fi
  else
    bad "state lacks central/agent_token"
  fi
}

json_field() { python3 -c "import sys,json;print(json.load(sys.stdin).get('$1',''))" 2>/dev/null; }

test_e2e() {
  local url="https://127.0.0.1:8080" ap="" pass="" ip="127.0.0.1" domain="discord.com"
  while [ $# -gt 0 ]; do
    case "$1" in
      --url) url="${2%/}"; shift 2;;
      --admin-path) ap="$2"; shift 2;;
      --password) pass="$2"; shift 2;;
      --client-ip) ip="$2"; shift 2;;
      --domain) domain="$2"; shift 2;;
      *) shift;;
    esac
  done
  need curl; need dig; need python3
  if [ -z "$ap" ]; then
    ap=$(journalctl -u arta-dns -o cat --no-pager 2>/dev/null | grep -oE '/[0-9a-f]{16}/dash' | tail -1 | cut -d/ -f2)
  fi
  [ -n "$ap" ] || { bad "cannot determine admin path; pass --admin-path"; return; }
  if [ -z "$pass" ]; then
    read -rsp "admin password: " pass; echo
  fi
  echo "== end to end =="
  local -a curlk=()
  case "$url" in https://127.0.0.1*|https://localhost*) curlk=(-k); warn "local HTTPS uses a certificate for the panel domain; -k enabled for this test";; esac
  local tmp; tmp=$(mktemp); chmod 600 "$tmp"
  local body; body=$(python3 -c 'import json,sys;print(json.dumps({"username":"admin","password":sys.argv[1]}))' "$pass")
  if ! curl -fsS ${curlk[@]+"${curlk[@]}"} -X POST "$url/$ap/api/auth/login" -H 'Content-Type: application/json' \
      -d "$body" -o "$tmp"; then
    bad "login failed"; rm -f "$tmp"; return
  fi
  local sess; sess=$(json_field token < "$tmp")
  rm -f "$tmp"
  [ -n "$sess" ] && ok "admin login" || { bad "login returned no token"; return; }
  local auth=(-H "Authorization: Bearer $sess")

  # Ensure the test source IP is a known subscriber.
  local clients; clients=$(curl -fsS ${curlk[@]+"${curlk[@]}"} "${auth[@]}" "$url/$ap/api/v1/clients") || { bad "cannot list clients"; return; }
  if ! echo "$clients" | python3 -c 'import sys,json; ip=sys.argv[1]; print(any(ip in c.get("allowed_ips",[]) for c in json.load(sys.stdin).get("clients",[])))' "$ip" | grep -q True; then
    warn "no client bound to $ip; creating arta-selftest"
    curl -fsS ${curlk[@]+"${curlk[@]}"} -X POST "${auth[@]}" -H 'Content-Type: application/json' \
      -d "{\"name\":\"arta-selftest\",\"ip\":\"$ip\",\"enabled\":true,\"traffic_limit_gb\":0}" \
      "$url/$ap/api/v1/clients" >/dev/null || { bad "could not create test client"; return; }
  else
    ok "client bound to $ip"
  fi

  local nodes; nodes=$(curl -fsS ${curlk[@]+"${curlk[@]}"} "${auth[@]}" "$url/$ap/api/v3/nodes") || { bad "cannot list nodes"; return; }
  local node_ips; node_ips=$(echo "$nodes" | python3 -c 'import sys,json; print(" ".join(n["public_ipv4"] for n in json.load(sys.stdin).get("nodes",[]) if n.get("health",{}).get("healthy")))')
  [ -n "$node_ips" ] && ok "healthy nodes: $node_ips" || { bad "no healthy exit node; install/enroll an agent first"; return; }

  local ans; ans=$(dig +short +time=3 +tries=1 @127.0.0.1 "$domain" A | head -1)
  if echo " $node_ips " | grep -q " $ans "; then ok "PROXY A $domain -> $ans"; else bad "PROXY A $domain = ${ans:-empty}, want one of: $node_ips"; fi
  local h65; h65=$(dig +short +time=3 +tries=1 @127.0.0.1 "$domain" TYPE65 | wc -l | tr -d ' ')
  [ "$h65" = "0" ] && ok "HTTPS RR is empty (no leak)" || bad "TYPE65 returned $h65 records"
  local direct; direct=$(dig +short +time=3 +tries=1 @127.0.0.1 example.com A | head -1)
  [ -n "$direct" ] && ok "DIRECT example.com -> $direct" || bad "DIRECT example.com returned nothing"

  local tls_ip="${ans:-}"; [ -n "$tls_ip" ] || tls_ip=$(echo "$node_ips" | awk '{print $1}')
  local code; code=$(curl -sS -o /dev/null -w '%{http_code}' --max-time 12 \
    --resolve "$domain:443:$tls_ip" "https://$domain/" 2>/dev/null || true)
  case "$code" in 2*|3*) ok "TLS relay through $domain (HTTP $code)";; *) warn "TLS relay check returned ${code:-000} (destination may block the exit IP)";; esac
}

cmd="${1:-}"; shift || true
case "$cmd" in
  central) test_central "$@" ;;
  exit) test_exit "$@" ;;
  e2e) test_e2e "$@" ;;
  -h|--help|"") usage ;;
  *) echo "unknown: $cmd"; usage; exit 2 ;;
esac
exit "$FAIL"

