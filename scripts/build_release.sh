#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

DIST_DIR="$ROOT_DIR/dist"
STAGE_DIR="$DIST_DIR/.stage-win64"
ZIP_NAME="workpin-win64.zip"
ZIP_PATH="$DIST_DIR/$ZIP_NAME"
SHA_PATH="$DIST_DIR/${ZIP_NAME}.sha256"
EXE_PATH="$DIST_DIR/workpin.exe"

cleanup() {
  rm -rf "$STAGE_DIR"
  rm -f "$EXE_PATH"
}
trap cleanup EXIT

export GOTOOLCHAIN=local
export GOPROXY=off
export GOFLAGS=""

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1"
  else
    echo "FAIL: 未找到 sha256sum 或 shasum 命令" >&2
    exit 1
  fi
}

sha256_check() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum -c "$1"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 -c "$1"
  else
    echo "FAIL: 未找到 sha256sum 或 shasum 命令" >&2
    exit 1
  fi
}

echo "=== [1/7] 环境与离线参数校验 ==="
echo "ROOT_DIR=$ROOT_DIR"
echo "GOTOOLCHAIN=$GOTOOLCHAIN"
echo "GOPROXY=$GOPROXY"
echo "Target: GOOS=windows GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0"
go version

echo ""
echo "=== [2/7] 全仓竞态测试 (宿主机 -race) 与 Windows 交叉 go vet ==="
go test -mod=vendor -race -count=1 ./...
GOOS=windows GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 go vet -mod=vendor ./...

echo ""
echo "=== [3/7] 离线静态依赖审计 ==="
# 3.1 检查 workpin/... 自身所有包的直接导入，严禁直接导入 net、net/*、crypto/tls
IMPORTS_REPORT="$(GOOS=windows GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 go list -mod=vendor -f '{{.ImportPath}}: {{join .Imports " "}}' ./...)"
echo "$IMPORTS_REPORT"

FORBIDDEN_FOUND=0
while IFS= read -r line; do
  pkg="${line%%:*}"
  imports="${line#*: }"
  for imp in $imports; do
    if [[ "$imp" == "net" || "$imp" == net/* || "$imp" == "crypto/tls" ]]; then
      echo "ERROR: 包 $pkg 直接导入了禁止的网络/TLS 包: $imp" >&2
      FORBIDDEN_FOUND=1
    fi
  done
done <<< "$IMPORTS_REPORT"

if [[ "$FORBIDDEN_FOUND" -ne 0 ]]; then
  echo "FAIL: 静态依赖审计发现禁止的网络或 TLS 直接导入！" >&2
  exit 1
fi
echo "OK: workpin/... 直接导入审计通过（零 net / net/* / crypto/tls）"

# 3.2 使用 Go 原生 AST 审计全仓动态 DLL 加载，严格限定 golang.org/x/sys/windows.NewLazySystemDLL 与 7 项系统白名单
GOPROXY=off GOTOOLCHAIN=local go run -mod=vendor ./scripts/audit_release.go -mode=source -root="$ROOT_DIR"

echo ""
echo "=== [4/7] 离线构建 Windows amd64 GUI 可执行文件 ==="
mkdir -p "$DIST_DIR"
rm -f "$EXE_PATH" "$ZIP_PATH" "$SHA_PATH"

GOOS=windows GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 \
  go build -mod=vendor -trimpath -ldflags="-H=windowsgui -s -w" \
  -o "$EXE_PATH" ./cmd/workpin

ls -lh "$EXE_PATH"

echo ""
echo "=== [5/7] 校验 PE 头、子系统与静态导入表 ==="
go version -m "$EXE_PATH"

GOPROXY=off GOTOOLCHAIN=local go run -mod=vendor ./scripts/audit_release.go -mode=pe -exe="$EXE_PATH"

EXE_SHA256="$(sha256_file "$EXE_PATH" | awk '{print $1}')"
echo "workpin.exe SHA-256: $EXE_SHA256"

echo ""
echo "=== [6/7] 组装干净绿色交付目录并打包 dist/$ZIP_NAME ==="
rm -rf "$STAGE_DIR"
mkdir -p "$STAGE_DIR"

cp "$EXE_PATH" "$STAGE_DIR/workpin.exe"
cp "$ROOT_DIR/assets/config.default.json" "$STAGE_DIR/config.json"
cp "$ROOT_DIR/assets/README_QUICKSTART.txt" "$STAGE_DIR/README_QUICKSTART.txt"

# 严禁混入 .DS_Store 或其他隐藏文件
find "$STAGE_DIR" -name '.DS_Store' -delete
STAGE_COUNT="$(find "$STAGE_DIR" -maxdepth 1 -type f | wc -l | tr -d ' ')"
if [[ "$STAGE_COUNT" -ne 3 ]]; then
  echo "FAIL: 打包目录文件数量异常（期望 3，实际 $STAGE_COUNT）" >&2
  ls -la "$STAGE_DIR" >&2
  exit 1
fi

(
  cd "$STAGE_DIR"
  zip -X -q -r "$ZIP_PATH" workpin.exe config.json README_QUICKSTART.txt
)

echo ""
echo "=== [7/7] 生成 SHA-256 校验文件并验证交付产物 ==="
(
  cd "$DIST_DIR"
  sha256_file "$ZIP_NAME" > "${ZIP_NAME}.sha256"
  sha256_check "${ZIP_NAME}.sha256"
)

echo ""
echo "=== 交付产物摘要 ==="
echo "交付包路径: dist/$ZIP_NAME"
echo "校验和文件: dist/${ZIP_NAME}.sha256"
echo "压缩包内容:"
unzip -l "$ZIP_PATH"
echo "ZIP SHA-256: $(cat "$SHA_PATH")"
echo "EXE SHA-256: $EXE_SHA256  workpin.exe"
echo "ALL CHECKS PASSED."
