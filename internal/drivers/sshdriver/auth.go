package sshdriver

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// agentDialTimeout 限制连接本机 ssh-agent 的等待时间，避免 socket 卡死时占住网关。
const agentDialTimeout = 5 * time.Second

// buildAuth 按认证方式构造 SSH 认证方法。返回的 cleanup 在握手结束后关闭
// agent 连接：agent 密钥的签名在握手期间才发生，连接必须保持到 NewClientConn 返回。
func buildAuth(cfg Config) (ssh.AuthMethod, func(), error) {
	switch cfg.AuthMethod {
	case "", "password":
		if cfg.Password == "" {
			return nil, nil, fmt.Errorf("password is required")
		}
		return ssh.Password(cfg.Password), func() {}, nil
	case "privateKey":
		method, err := privateKeyAuth(cfg.PrivateKey, cfg.PrivateKeyPassphrase)
		if err != nil {
			return nil, nil, err
		}
		return method, func() {}, nil
	case "agent":
		return agentAuth()
	default:
		return nil, nil, fmt.Errorf("unsupported SSH auth method: %s", cfg.AuthMethod)
	}
}

// privateKeyAuth 先按无口令解析，未加密私钥立即可用，也兼容用户多填了口令的情况；
// 只有确认私钥已加密时才要求口令并用它解析。错误信息不回显私钥内容。
func privateKeyAuth(raw, passphrase string) (ssh.AuthMethod, error) {
	if raw == "" {
		return nil, fmt.Errorf("privateKey is required")
	}
	signer, err := ssh.ParsePrivateKey([]byte(raw))
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if !errors.As(err, &missing) {
			return nil, fmt.Errorf("failed to parse SSH private key: %w", err)
		}
		if passphrase == "" {
			return nil, fmt.Errorf("SSH private key is encrypted; passphrase is required")
		}
		signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(raw), []byte(passphrase))
		if err != nil {
			return nil, fmt.Errorf("invalid SSH private key passphrase or unsupported key format")
		}
	}
	return ssh.PublicKeys(signer), nil
}

// agentAuth 通过平台相关的 openAgentConn 连接本机 ssh-agent，并在认证前确认
// agent 至少有一个身份，避免握手阶段只得到笼统的 "unable to authenticate"。
func agentAuth() (ssh.AuthMethod, func(), error) {
	conn, err := openAgentConn()
	if err != nil {
		return nil, nil, err
	}
	signers, err := agent.NewClient(conn).Signers()
	if err != nil {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("failed to read ssh-agent keys: %w", err)
	}
	if len(signers) == 0 {
		_ = conn.Close()
		return nil, nil, fmt.Errorf("ssh-agent has no usable keys; run ssh-add to add a private key first")
	}
	return ssh.PublicKeys(signers...), func() { _ = conn.Close() }, nil
}
