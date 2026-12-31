//go:build windows

package sshdriver

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
)

// Windows OpenSSH 的 ssh-agent 通过命名管道暴露，不存在 Unix socket。
const windowsAgentPipe = `\\.\pipe\openssh-ssh-agent`

// openAgentConn 优先按 SSH_AUTH_SOCK 连接（Windows 上可能是命名管道路径，
// 也可能是 Git Bash/MSYS 等提供的 AF_UNIX socket），否则回退到 OpenSSH 默认管道。
func openAgentConn() (io.ReadWriteCloser, error) {
	if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
		if strings.HasPrefix(strings.ToLower(sock), `\\.\pipe\`) {
			if conn, err := openWindowsPipe(sock); err == nil {
				return conn, nil
			}
		} else if conn, err := net.DialTimeout("unix", sock, agentDialTimeout); err == nil {
			return conn, nil
		}
	}
	conn, err := openWindowsPipe(windowsAgentPipe)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Windows ssh-agent (make sure the OpenSSH Authentication Agent service is running): %w", err)
	}
	return conn, nil
}

// openWindowsPipe 以读写方式打开命名管道；返回的 *os.File 只用于 agent 的
// 请求/响应读写，不需要 SetDeadline。
func openWindowsPipe(path string) (io.ReadWriteCloser, error) {
	return os.OpenFile(path, os.O_RDWR, 0)
}
