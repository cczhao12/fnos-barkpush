#!/usr/bin/env bash
#
# 本地 / CI 通用打包脚本：只编译 x86_64（amd64）二进制，再打成 fpk
#   用法：./scripts/build.sh            生成未签名 fpk（本地调试用）
#         ./scripts/build.sh --sign     使用开发者证书签名（需 fnpack cert import 过）
#
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

FNPCK_VERSION="${FNPCK_VERSION:-1.3.4}"
TOOLS_DIR="$ROOT/.tools"
DIST_DIR="$ROOT/dist"

SIGN_ARGS="--nosign"
if [ "${1:-}" = "--sign" ]; then
    SIGN_ARGS=""
fi

VERSION=$(sed -n 's/^version[[:space:]]*=[[:space:]]*//p' fpk/manifest | head -n 1 | tr -d '[:space:]')
APPNAME=$(sed -n 's/^appname[[:space:]]*=[[:space:]]*//p' fpk/manifest | head -n 1 | tr -d '[:space:]')
PLATFORM=$(sed -n 's/^platform[[:space:]]*=[[:space:]]*//p' fpk/manifest | head -n 1 | tr -d '[:space:]')

echo "==> 打包 $APPNAME $VERSION ($PLATFORM)"

# ---------- 准备 Go ----------
GO_BIN="${GO_BIN:-}"
if [ -z "$GO_BIN" ]; then
    if command -v go >/dev/null 2>&1; then
        GO_BIN="$(command -v go)"
    elif [ -x /opt/go/bin/go ]; then
        GO_BIN=/opt/go/bin/go
    elif [ -x /usr/local/go/bin/go ]; then
        GO_BIN=/usr/local/go/bin/go
    else
        echo "未找到 go，请先安装 Go 1.20+" >&2
        exit 1
    fi
fi
echo "==> Go：$("$GO_BIN" version)"

# ---------- 准备 fnpack ----------
mkdir -p "$TOOLS_DIR"
FNPCK="$TOOLS_DIR/fnpack"
if [ ! -x "$FNPCK" ]; then
    case "$(uname -s)-$(uname -m)" in
        Linux-x86_64)  ARCH=linux-amd64 ;;
        Linux-aarch64) ARCH=linux-arm ;;
        Darwin-arm64)  ARCH=darwin-arm64 ;;
        Darwin-x86_64) ARCH=darwin-amd64 ;;
        *) echo "不支持的平台：$(uname -s) $(uname -m)" >&2; exit 1 ;;
    esac
    URL="https://static2.fnnas.com/fnpack/fnpack-${FNPCK_VERSION}-${ARCH}"
    echo "==> 下载 fnpack：$URL"
    curl -fsSL "$URL" -o "$FNPCK"
    chmod +x "$FNPCK"
fi

# ---------- 清理垃圾文件 ----------
find fpk -name '__pycache__' -type d -prune -exec rm -rf {} + 2>/dev/null || true
find fpk -name '*.pyc' -delete 2>/dev/null || true
find fpk -name '.DS_Store' -delete 2>/dev/null || true
# 清残留（含旧的双架构 arm64，避免被误打进新包）
rm -f fpk/app/server/barkpush-linux-amd64 fpk/app/server/barkpush-linux-arm64

# ---------- 编译（当前只出 x86_64 / amd64） ----------
LDFLAGS="-s -w -X main.buildVersion=${VERSION}"
echo "==> 编译 linux/amd64"
(cd src && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 \
    "$GO_BIN" build -trimpath -ldflags "$LDFLAGS" \
    -o "$ROOT/fpk/app/server/barkpush-linux-amd64" .)
chmod 755 fpk/app/server/barkpush-linux-amd64
ls -lh fpk/app/server/barkpush-linux-amd64

# ---------- 打包前自检 ----------
if command -v python3 >/dev/null 2>&1; then
    python3 - <<'PY'
import json, pathlib, sys
bad = []
for p in pathlib.Path('fpk').rglob('*'):
    if p.is_file() and (p.name in ('privilege', 'resource', 'config') or p.parent.name == 'wizard'):
        try:
            json.loads(p.read_text(encoding='utf-8'))
        except Exception as e:
            bad.append(f'{p}: {e}')
if bad:
    print('\n'.join(bad)); sys.exit(1)
print('JSON 校验通过')
PY
fi

for f in fpk/cmd/*; do
    [ -f "$f" ] || continue
    if head -n 1 "$f" 2>/dev/null | grep -q 'bash'; then
        chmod +x "$f"
        bash -n "$f"
    fi
done
echo "生命周期脚本校验通过"

# ---------- 打包 ----------
rm -rf "$DIST_DIR"
mkdir -p "$DIST_DIR"

if [ -n "$SIGN_ARGS" ]; then
    "$FNPCK" build $SIGN_ARGS --directory fpk
else
    echo "==> 使用已导入的开发者证书签名"
    "$FNPCK" build --directory fpk
fi

OUT="$DIST_DIR/${APPNAME}-${VERSION}-${PLATFORM}.fpk"
mv -f "${APPNAME}.fpk" "$OUT"
echo "==> 完成：$OUT"
ls -lh "$OUT"
