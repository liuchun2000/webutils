//go:build !unix && !windows

package sshdriver

import (
	"fmt"
	"io"
)

// openAgentConn 在不支持 Unix socket 与 Windows 命名管道的平台上不可用。
func openAgentConn() (io.ReadWriteCloser, error) {
	return nil, fmt.Errorf("ssh-agent is not supported on this platform")
}
