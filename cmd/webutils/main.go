// webutils —— 本地网络工具集。
// 单二进制本地服务：浏览器访问 http://localhost:port 即可使用，
// 所有协议连接由本地服务发起，隐私数据不出本机。
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	assets "github.com/liuchun2000/webutils"
	"github.com/liuchun2000/webutils/internal/drivers/httpdriver"
	"github.com/liuchun2000/webutils/internal/drivers/mqttdriver"
	"github.com/liuchun2000/webutils/internal/drivers/sshdriver"
	"github.com/liuchun2000/webutils/internal/drivers/tcpdriver"
	"github.com/liuchun2000/webutils/internal/drivers/udpdriver"
	"github.com/liuchun2000/webutils/internal/drivers/wsdriver"
	"github.com/liuchun2000/webutils/internal/gateway"
	"github.com/liuchun2000/webutils/internal/server"
	"github.com/liuchun2000/webutils/internal/session"
)

// version 默认版本号，构建时可由 -ldflags -X 覆盖，供 /api/info 与 WS info 共用。
var version = "0.1.0"

func main() {
	port := flag.Int("port", portFromEnvOr(8421), "listen port")
	host := flag.String("host", "127.0.0.1", "bind host (keep 127.0.0.1 for privacy)")
	open := flag.Bool("open", false, "open browser after start")
	flag.Parse()

	if *port < 1 || *port > 65535 {
		log.Fatalf("invalid -port %d: must be between 1 and 65535", *port)
	}
	if *host == "" {
		log.Fatal("invalid -host: must not be empty")
	}

	addr := net.JoinHostPort(*host, strconv.Itoa(*port))
	if !isLoopbackHost(*host) {
		// 本工具没有鉴权与 Origin 校验，绑定到非回环地址会把控制面暴露给其他主机；
		// 只警告不阻止，由用户自行承担局域网暴露的风险。
		log.Printf("WARNING: binding to %s exposes webutils to other network hosts; it has no authentication. Use -host 127.0.0.1 unless you accept that risk.", *host)
	}

	// 驱动注册：新增协议时在此追加一行
	reg := session.NewRegistry()
	reg.Register(httpdriver.New())
	reg.Register(tcpdriver.New())
	reg.Register(udpdriver.New())
	reg.Register(wsdriver.New())
	reg.Register(sshdriver.New())
	reg.Register(mqttdriver.New())
	mgr := session.NewManager(reg)

	gw := gateway.New(mgr, gateway.ServerInfo{
		Version: version,
		Drivers: reg.Names(),
	})

	handler := server.New(mgr, gw, assets.DistFS())
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	url := fmt.Sprintf("http://%s/", net.JoinHostPort(displayHost(*host), strconv.Itoa(*port)))
	log.Printf("webutils serving at %s", url)

	if *open {
		go openBrowser(url)
	}

	// 收到 Ctrl-C / SIGTERM 时关闭 WS 连接并回收活跃会话；
	// 端口占用等启动失败直接打印可操作的提示并退出。
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	select {
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("failed to serve on %s: %v (the port may be in use; choose another with -port or WEBUTILS_PORT)", addr, err)
		}
	case <-sigCtx.Done():
		log.Printf("shutting down")
		gw.Shutdown()
		mgr.CloseAll()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}
}

// isLoopbackHost 判断绑定地址是否只接受本机访问。
// localhost 与回环 IP（127.0.0.0/8、::1）视为回环；通配地址 0.0.0.0、::、
// 局域网 IP 与普通主机名都按对外暴露处理。
func isLoopbackHost(host string) bool {
	h := trimHostBrackets(host)
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// displayHost 选择启动日志里展示的访问主机：通配绑定用 localhost 便于本机直接打开，
// 指定具体地址时用用户给定的地址。
func displayHost(host string) string {
	h := trimHostBrackets(host)
	if h == "0.0.0.0" || h == "::" {
		return "localhost"
	}
	return h
}

// trimHostBrackets 去掉 IPv6 字面量外层的方括号，便于 net.ParseIP 识别。
func trimHostBrackets(host string) string {
	h := strings.TrimSpace(host)
	if strings.HasPrefix(h, "[") && strings.HasSuffix(h, "]") {
		return h[1 : len(h)-1]
	}
	return h
}

// portFromEnvOr 读取 WEBUTILS_PORT，无效时用默认值。
func portFromEnvOr(def int) int {
	if v := os.Getenv("WEBUTILS_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 65536 {
			return n
		}
	}
	return def
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Run(); err != nil {
		log.Printf("open browser: %v", err)
	}
}
