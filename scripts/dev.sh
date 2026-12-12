#!/usr/bin/env bash
#
# 本地开发：不装 NAS 也能跑起来调界面
#   ./scripts/dev.sh            默认 8317 端口
#   PORT=9000 ./scripts/dev.sh  指定端口
#
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
PORT="${PORT:-8317}"
DATA="${DATA:-$ROOT/.devdata}"

GO_BIN="${GO_BIN:-}"
if [ -z "$GO_BIN" ]; then
    if command -v go >/dev/null 2>&1; then
        GO_BIN="$(command -v go)"
    elif [ -x /opt/go/bin/go ]; then
        GO_BIN=/opt/go/bin/go
    else
        echo "未找到 go" >&2
        exit 1
    fi
fi

mkdir -p "$DATA"
BIN="$DATA/barkpush-dev"

echo "==> 编译"
(cd "$ROOT/src" && "$GO_BIN" build -o "$BIN" .)

echo "==> 界面：http://127.0.0.1:${PORT}"
echo "==> 数据：$DATA"
echo "==> Ctrl+C 结束"

TRIM_APPDEST="$ROOT/fpk/app" \
TRIM_PKGVAR="$DATA" \
TRIM_SERVICE_PORT="$PORT" \
TRIM_APPVER="dev" \
BARKPUSH_DEBUG=1 \
exec "$BIN"
