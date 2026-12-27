#!/bin/sh
# webutils 安装脚本（macOS / Linux）：识别当前平台与架构，从 GitHub Releases 下载对应的
# 发布包，校验 SHA-256 后把单文件二进制安装到用户目录，并提示 PATH 配置。
#
# 用法：
#   curl -fsSL https://raw.githubusercontent.com/liuchun2000/webutils/main/install.sh | sh
#   sh install.sh [-v <版本>] [-d <安装目录>]
# 环境变量 WEBUTILS_VERSION / WEBUTILS_INSTALL_DIR 等价于 -v / -d，命令行参数优先。
#
# 仅依赖 POSIX sh、curl、tar 与 sha256sum 或 shasum，macOS 自带环境即可直接运行。
set -eu

REPO="liuchun2000/webutils"
VERSION="${WEBUTILS_VERSION:-}"
INSTALL_DIR="${WEBUTILS_INSTALL_DIR:-}"
TMP_DIR=""
STAGE=""

usage() {
  cat <<'EOF'
用法: install.sh [选项]
  -v, --version <版本>   指定版本（如 v0.1.0 或 0.1.0），默认最新正式版
  -d, --dir <目录>       安装目录，默认 ~/.local/bin
  -h, --help             显示本帮助
EOF
}

die() {
  echo "错误: $*" >&2
  exit 1
}

# 中断或异常退出时清理临时目录与未完成的安装文件，避免残留半成品
cleanup() {
  [ -n "$TMP_DIR" ] && rm -rf "$TMP_DIR"
  [ -n "$STAGE" ] && rm -f "$STAGE"
  return 0
}
trap cleanup EXIT
trap 'exit 130' INT TERM

while [ $# -gt 0 ]; do
  case "$1" in
    -v|--version)
      [ $# -ge 2 ] || die "$1 需要参数"
      VERSION="$2"
      shift 2
      ;;
    -d|--dir)
      [ $# -ge 2 ] || die "$1 需要参数"
      INSTALL_DIR="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      die "未知参数: ${1}（-h 查看帮助）"
      ;;
  esac
done

command -v curl >/dev/null 2>&1 || die "需要 curl"
command -v tar >/dev/null 2>&1 || die "需要 tar"

# 平台/架构映射到 GoReleaser 的命名（darwin/linux × amd64/arm64）
case "$(uname -s)" in
  Darwin) OS=darwin ;;
  Linux) OS=linux ;;
  *) die "不支持的平台: $(uname -s)（本脚本支持 macOS / Linux，Windows 请用 install.bat）" ;;
esac
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  arm64|aarch64) ARCH=arm64 ;;
  *) die "不支持的架构: $(uname -m)（仅提供 amd64 / arm64 发布包）" ;;
esac

# 未指定版本时解析最新正式版标签：先查 GitHub API，失败则回退到 releases/latest 的跳转地址
if [ -z "$VERSION" ]; then
  TAG=$(curl -fsSL --connect-timeout 10 --max-time 20 "https://api.github.com/repos/$REPO/releases/latest" 2>/dev/null \
    | grep -m1 '"tag_name"' \
    | sed -E 's/.*"tag_name"[[:space:]]*:[[:space:]]*"([^"]+)".*/\1/' || true)
  if [ -z "$TAG" ]; then
    TAG=$(curl -fsSL --connect-timeout 10 --max-time 20 -I -o /dev/null -w '%{url_effective}' "https://github.com/$REPO/releases/latest" 2>/dev/null || true)
    TAG=${TAG##*/}
  fi
  case "$TAG" in
    v[0-9]*) ;;
    *) die "无法获取最新版本，请用 --version 指定（如 --version v0.1.0）" ;;
  esac
else
  TAG="v${VERSION#v}"
fi

NUM="${TAG#v}"
ASSET="webutils_${NUM}_${OS}_${ARCH}.tar.gz"
BASE_URL="https://github.com/$REPO/releases/download/$TAG"

TMP_DIR=$(mktemp -d 2>/dev/null || mktemp -d -t webutils)

echo "下载 webutils ${NUM}（${OS}/${ARCH}）..."
curl -fsSL --connect-timeout 20 --retry 3 --retry-delay 2 --speed-limit 2048 --speed-time 30 \
  -o "$TMP_DIR/$ASSET" "$BASE_URL/$ASSET" \
  || die "下载失败: $BASE_URL/$ASSET"

# 校验 SHA-256：下载或比对失败一律中止安装（fail-closed），避免未经校验的二进制被装入。
# 只挑出当前产物的那一行做校验，避免因其他平台文件未下载而报错。
curl -fsSL --connect-timeout 20 --max-time 90 -o "$TMP_DIR/checksums.txt" "$BASE_URL/checksums.txt" \
  || die "无法下载 checksums.txt，无法校验安装包，已中止"

grep -F "  $ASSET" "$TMP_DIR/checksums.txt" > "$TMP_DIR/$ASSET.sha256" \
  && [ -s "$TMP_DIR/$ASSET.sha256" ] \
  || die "checksums.txt 中未找到 ${ASSET}，无法校验安装包，已中止"

if command -v sha256sum >/dev/null 2>&1; then
  echo "校验 SHA-256..."
  (cd "$TMP_DIR" && sha256sum -c "$ASSET.sha256" >/dev/null) \
    || die "SHA-256 校验失败，下载文件可能损坏或已被篡改，请重试"
elif command -v shasum >/dev/null 2>&1; then
  echo "校验 SHA-256..."
  (cd "$TMP_DIR" && shasum -a 256 -c "$ASSET.sha256" >/dev/null) \
    || die "SHA-256 校验失败，下载文件可能损坏或已被篡改，请重试"
else
  die "未找到 sha256sum/shasum，无法校验安装包，已中止"
fi

tar -xzf "$TMP_DIR/$ASSET" -C "$TMP_DIR" || die "解压失败"
[ -f "$TMP_DIR/webutils" ] || die "发布包中缺少 webutils"

if [ -z "$INSTALL_DIR" ]; then
  [ -n "${HOME:-}" ] || die "HOME 未设置，请用 --dir 指定安装目录"
  INSTALL_DIR="$HOME/.local/bin"
fi
BIN="$INSTALL_DIR/webutils"
mkdir -p "$INSTALL_DIR" || die "无法创建安装目录: $INSTALL_DIR"

# 先复制到同目录临时文件再 mv 原子替换，覆盖正在运行中的旧版本也不会失败
STAGE="$INSTALL_DIR/.webutils.tmp.$$"
cp "$TMP_DIR/webutils" "$STAGE"
chmod 0755 "$STAGE"
mv -f "$STAGE" "$BIN"
STAGE=""

# 通过浏览器下载再上传到本机的文件可能带隔离属性，会导致 Gatekeeper 拒绝执行
if [ "$OS" = darwin ] && command -v xattr >/dev/null 2>&1; then
  xattr -d com.apple.quarantine "$BIN" 2>/dev/null || true
fi

echo "已安装 webutils ${NUM} 到 ${BIN}"
case ":$PATH:" in
  *":$INSTALL_DIR:"*)
    echo "启动：webutils -open"
    ;;
  *)
    echo "当前 PATH 不包含 ${INSTALL_DIR}，请把下面一行加入 ~/.zshrc 或 ~/.bashrc 后重开终端："
    echo "  export PATH=\"$INSTALL_DIR:\$PATH\""
    echo "配置前可直接运行：$BIN -open"
    ;;
esac
echo "启动后浏览器访问 http://127.0.0.1:8421/（默认仅监听本机）"
