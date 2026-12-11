Arta Smart DNS / HyperDNS fork — Linux release
==============================================

Build: commit c2e8aa9, version 2.2.0, CGO disabled, static ELF, stripped.

CONTENTS
  hyperdns                         central resolver + panel + control plane
  arta-exit                        exit-node agent + SNI relay
  install-arta.sh                  one-command installer (central / exit / test)
  arta-test.sh                     post-install checks (central / exit / e2e)
  config.central.example.json      bootstrap config (domain empty, relay on)
  arta-dns.service, arta-exit.service
  LICENSE, NOTICE, licenses/

INSTALL — IRAN (central)
  sudo ./install-arta.sh central --email ops@example.com
  # optional: --ip PUBLIC_IP --web-port 8080 --no-firewall
  # prints the admin path and first password once, then runs a smoke test
  ssh -L 8080:127.0.0.1:8080 root@IRAN_IP
  # open http://127.0.0.1:8080/<admin>/dash/ , set domain, issue certificate
  # then set sniproxy.enabled=false in /opt/arta/config.json and restart

INSTALL — EXIT
  sudo ./install-arta.sh exit --central https://dns.example.com:8080 --token ENROLL_TOKEN
  # creates /opt/arta-exit, enrolls, installs the unit, opens relay ports, tests

TEST
  sudo ./install-arta.sh test central
  sudo ./install-arta.sh test exit
  sudo ./install-arta.sh test e2e --url https://dns.example.com:8080 --client-ip 127.0.0.1

PORTS
  Iran: 53/udp,53/tcp, 80/tcp, 8080/tcp (panel+agent), optionally 853/8443
  Exit: 80,443,5222,5223,2099,8393 tcp

NOTES
  - The bootstrap config intentionally has tls.domain empty: the first certificate
    is issued from the panel while the relay serves HTTP-01 on port 80.
  - Never expose the panel without TLS; use the SSH tunnel for bootstrap.
  - Before public sale: add mTLS, node-side quota/metering and path probes.
