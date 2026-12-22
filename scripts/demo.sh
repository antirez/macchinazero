#!/bin/sh
# A private, disposable demo with its own local moderator account.
set -eu
umask 077
dir=$(mktemp -d /tmp/macchinazero.XXXXXXXX)
cleanup() {
    if [ -n "${redis_pid:-}" ]; then
        kill "$redis_pid" 2>/dev/null || true
        wait "$redis_pid" 2>/dev/null || true
    fi
    rm -rf "$dir"
}
trap cleanup EXIT
trap 'exit 130' INT TERM
export REDIS_URL="$dir/redis.sock"
unset MZ_RANGES MZ_MOD_URL MZ_MOD_KEY MZ_MOD_MODEL
go build -o "$dir/mz" .
"${REDIS_SERVER:-redis-server}" --port 0 --unixsocket "$REDIS_URL" \
    --dir "$dir" --save "" --appendonly no >"$dir/redis.log" 2>&1 &
redis_pid=$!
i=0
while [ ! -S "$REDIS_URL" ]; do
    i=$((i + 1))
    if [ "$i" -gt 100 ] || ! kill -0 "$redis_pid" 2>/dev/null; then
        cat "$dir/redis.log" >&2
        exit 1
    fi
    sleep .05
done
addr="127.0.0.1:${PORT:-8080}"
origin="http://$addr"
if [ "${DEMO_HOST:-}" = localhost ]; then
    origin="http://localhost:${PORT:-8080}"
fi
if [ "${1:-}" = miniere ]; then
    printf 'Open %s/miniere for free practice. For an online match use 2, 4 or 8 browser profiles.\n' "$origin"
    for player in orso talpa gatto lupo volpe gufo lepre riccio; do
        printf '%s  ' "$player"
        "$dir/mz" -demo -founder "$player"
    done
else
    printf 'Disposable demo. Sign in as operator with this temporary access key\n'
    "$dir/mz" -demo -founder operator
fi
"$dir/mz" -demo -listen "$addr" -origin "$origin"
