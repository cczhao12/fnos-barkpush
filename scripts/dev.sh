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

mkdir -p "$DATA"

echo "==> 界面：http://127.0.0.1:${PORT}"
echo "==> 数据：$DATA"
echo "==> Ctrl+C 结束"

TRIM_APPDEST="$ROOT/fpk/app" \
TRIM_PKGVAR="$DATA" \
TRIM_SERVICE_PORT="$PORT" \
TRIM_APPVER="dev" \
exec python3 "$ROOT/fpk/app/server/barkpush.py"
