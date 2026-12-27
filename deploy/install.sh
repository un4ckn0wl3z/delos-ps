#!/usr/bin/env bash
# Delos PS server for seedboxes: no root, no package manager. Run again to update.
#
#   curl -fsSL https://raw.githubusercontent.com/un4ckn0wl3z/delos-ps/main/deploy/install.sh | PKG_ROOT=$HOME/torrents/rtorrent bash
#
# All optional: PKG_ROOT (folder with .pkg files), PORT, DIR (install folder),
# BINARY (a local server file instead of the latest release).
set -euo pipefail
REPO=un4ckn0wl3z/delos-ps
DIR="${DIR:-$HOME/delos-ps}"
ENVF="$DIR/delos-ps.env"
die() { echo "ERROR: $*" >&2; exit 1; }
fetch() { if command -v curl >/dev/null; then curl -fsSL --retry 3 -o "$2" "$1"; else wget -q -O "$2" "$1"; fi; }

case "$(uname -m)" in x86_64|amd64) ARCH=amd64 ;; aarch64|arm64) ARCH=arm64 ;; *) die "unsupported: $(uname -m)" ;; esac
mkdir -p "$DIR/data"; chmod 700 "$DIR" "$DIR/data"
OLD_PORT=; [ -f "$ENVF" ] && . "$ENVF" && OLD_PORT="${DELOSPS_LISTEN##*:}"

NEW="$DIR/delos-ps-server.new"
if [ -n "${BINARY:-}" ]; then cp "$BINARY" "$NEW"
else
  N="delos-ps-server-linux-$ARCH"; U="https://github.com/$REPO/releases/latest/download"
  fetch "$U/$N" "$NEW" || die "could not download $N"
  fetch "$U/SHA256SUMS" "$DIR/SHA256SUMS" || die "could not download SHA256SUMS"
  WANT="$(awk -v n="$N" '$2==n{print $1}' "$DIR/SHA256SUMS")"
  [ -n "$WANT" ] && [ "$(sha256sum "$NEW" | cut -d' ' -f1)" = "$WANT" ] || die "the download's checksum is wrong"
fi
chmod +x "$NEW"

if [ ! -f "$ENVF" ]; then
  for d in "${PKG_ROOT:-}" "$HOME/torrents/rtorrent" "$HOME/torrents"; do [ -n "$d" ] && [ -d "$d" ] && { PKG_ROOT="$d"; break; }; done
  [ -d "${PKG_ROOT:-}" ] || die "set PKG_ROOT to the folder with your .pkg files"
fi
PORT="${PORT:-${OLD_PORT:-26490}}"
PASS=
if [ ! -f "$DIR/data/users.json" ]; then PASS="$(LC_ALL=C tr -dc 'A-Za-z0-9' </dev/urandom 2>/dev/null | head -c 16 || true)"; fi
# your own lines (DELOSPS_TLS_CERT=…, DELOSPS_RTORRENT=…) stay
KEEP="$(grep -vE '^DELOSPS_(LISTEN|DATA|ROOT)=' "$ENVF" 2>/dev/null || true)"
( umask 077; cat > "$ENVF" <<EOF
DELOSPS_LISTEN=':$PORT'
DELOSPS_DATA='$DIR/data'
DELOSPS_ROOT='${PKG_ROOT:-${DELOSPS_ROOT:-}}'
$KEEP
EOF
)
cat > "$DIR/run.sh" <<'EOF'
#!/usr/bin/env bash
# run.sh start | stop | restart | status | ensure | user ...
D="$(cd "$(dirname "$0")" && pwd)"; P="$D/server.pid"
set -a; . "$D/delos-ps.env"; set +a
up() { [ -f "$P" ] && kill -0 "$(cat "$P")" 2>/dev/null; }
start() {
  up && { echo "already running"; return; }
  nohup "$D/delos-ps-server" >>"$D/server.log" 2>&1 & echo $! >"$P"
  sleep 1; up && echo started || { tail -5 "$D/server.log"; exit 1; }
}
stop() { up && kill "$(cat "$P")"; for _ in 1 2 3 4 5; do up || break; sleep 1; done; rm -f "$P"; }
case "${1:-start}" in
  start) start ;; stop) stop ;; restart) stop; start ;; ensure) up || start ;;
  status) up && echo running || echo "not running" ;;
  user) shift; exec "$D/delos-ps-server" user "$@" ;;
  *) echo "usage: run.sh start|stop|restart|status|user ..."; exit 2 ;;
esac
EOF
chmod +x "$DIR/run.sh"
"$DIR/run.sh" stop || true
mv -f "$NEW" "$DIR/delos-ps-server"
if [ -n "$PASS" ]; then DELOSPS_PASS="$PASS" "$DIR/run.sh" start; else "$DIR/run.sh" start; fi
if command -v crontab >/dev/null; then
  ( crontab -l 2>/dev/null | grep -vF "$DIR/run.sh" || true
    echo "@reboot $DIR/run.sh start >/dev/null 2>&1"
    echo "*/5 * * * * $DIR/run.sh ensure >/dev/null 2>&1" ) | crontab - || echo "(could not set up autostart)"
fi
echo; echo "Delos PS: http://$(hostname -f 2>/dev/null || hostname):$PORT  (https on the same port)"
[ -n "$PASS" ] && echo "User: admin   Password: $PASS   (shown once)"
exit 0
