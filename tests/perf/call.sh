#!/bin/sh
# Call delays: a fresh built-in server, a sender and a receiver in headless
# Chromium with fake devices that flash and beep together (call.mjs), and
# optionally tc netem on the server's answers. Manual only, not in CI (see
# README.md; Containerfile.call has everything it needs).
#
#   CHROME=<headless chromium> tests/perf/call.sh [label]
#   NETEM="delay 40ms 30ms loss 1%" ...   # needs root or CAP_NET_ADMIN
set -eu
root=$(cd "$(dirname "$0")/../.." && pwd)
perf="$root/tests/perf"
label=${1:-run}
tmp=${TMPDIR:-/tmp}
work=${WORK:-${tmp%/}/kallisti-perf-call}
port=${PORT:-18121}
mumble=${MUMBLE_PORT:-64840}
web=${WEB_DIR:-$root/apps/web/dist}
period=${PERIOD:-2}
: "${CHROME:?set CHROME to a headless Chromium (see README.md)}"
die() {
  echo "$*" >&2
  exit 1
}
[ -f "$web/index.html" ] || die "no web app in $web: run pnpm --filter @kallisti/web build"

mkdir -p "$work/bin" "$work/results"
rm -rf "$work/kallisti.db" "$work/kallisti.db-wal" "$work/kallisti.db-shm" "$work/uploads"
if [ -n "${SERVER_BIN:-}" ]; then cp "$SERVER_BIN" "$work/bin/server"; else (cd "$root/server" && go build -o "$work/bin/" ./cmd/server); fi

# The source: a white picture for 0.1 s and a 1 kHz beep for 0.1 s at the
# start of each period (640x480, 30 fps; 48 kHz mono), a grey bar on top
# all the time. Chromium loops them.
ffmpeg -loglevel error -y -f lavfi -i "color=black:s=640x480:r=30:d=$period,drawbox=c=gray:t=fill:h=40,drawbox=c=white:t=fill:enable='lt(t,0.1)'" -pix_fmt yuv420p "$work/flash.y4m"
ffmpeg -loglevel error -y -f lavfi -i "aevalsrc='if(lt(t,0.1),0.5*sin(2*PI*1000*t),0)':s=48000:d=$period" -ac 1 "$work/beep.wav"

pids=""
cleanup() {
  for p in $pids; do kill "$p" 2>/dev/null || true; done
  if [ -n "${NETEM:-}" ]; then tc qdisc del dev lo root 2>/dev/null || true; fi
  wait 2>/dev/null || true
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# Only what the server sends (voice and pictures to the receiver; the
# sender's upload stays clean): a fourth band of a prio qdisc on lo.
if [ -n "${NETEM:-}" ]; then
  tc qdisc add dev lo root handle 1: prio bands 4 priomap 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0
  # shellcheck disable=SC2086 # word splitting wanted
  tc qdisc add dev lo parent 1:4 handle 40: netem $NETEM
  tc filter add dev lo parent 1:0 protocol ip u32 match ip sport "$port" 0xffff flowid 1:4
  tc filter add dev lo parent 1:0 protocol ipv6 u32 match ip6 sport "$port" 0xffff flowid 1:4
fi

curl -s "http://localhost:$port/" >/dev/null && die "port $port is in use"
MEDIA_PREVIEWS=0 WEB_DIR="$web" LISTEN_PORT=$port MUMBLE_LISTEN=127.0.0.1:$mumble \
  DB_PATH="$work/kallisti.db" UPLOAD_DIR="$work/uploads" ALLOWED_ORIGINS="http://localhost:$port" \
  "$work/bin/server" >"$work/server.log" 2>&1 &
server_pid=$!
pids="$server_pid"
for _ in $(seq 100); do
  kill -0 "$server_pid" 2>/dev/null || die "server exited, see $work/server.log"
  curl -sf "http://localhost:$port/" >/dev/null && break
  sleep 0.1
done

# The fresh server's "General" voice channel is channel 1.
echo "$label${NETEM:+ (netem: $NETEM)}" | tee "$work/results/$label.txt"
PERIOD=$period node "$perf/call.mjs" "http://localhost:$port/voice/1" "$work/flash.y4m" "$work/beep.wav" "$work/results/$label.json" | tee -a "$work/results/$label.txt"
[ -z "${NETEM:-}" ] || tc -s qdisc show dev lo | grep -A1 netem
