//go:build unix

package sshdriver

import (
	"fmt"
	"io"
	"net"
	"os"
)

// openAgentConn 通过 Unix socket 连接本机 ssh-agent。macOS（launchd）、Linux 桌面
// 会话与 BSD 等都通过 SSH_AUTH_SOCK 暴露 socket，未设置时说明当前进程拿不到 agent。
func openAgentConn() (io.ReadWriteCloser, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, fmt.Errorf("ssh-agent unavailable: SSH_AUTH_SOCK is not set")
	}
	conn, err := net.DialTimeout("unix", sock, agentDialTimeout)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to ssh-agent: %w", err)
	}
	return conn, nil
}
