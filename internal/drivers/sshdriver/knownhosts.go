package sshdriver

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"
)

const (
	knownHostsVersion  = 1
	knownHostsDirPerm  = 0o700
	knownHostsFilePerm = 0o600
)

// knownHostsPath 返回主机指纹信任库路径；声明为变量便于单测注入临时目录。
var knownHostsPath = defaultKnownHostsPath

func defaultKnownHostsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".webutils", "ssh_known_hosts.json"), nil
}

type knownHostsStore struct {
	Version int               `json:"version"`
	Keys    map[string]string `json:"keys"`
}

var knownHostsMu sync.Mutex

// knownHostKey 规范化 host:port 作为信任库键。主机密钥属于服务器而非账号，
// 因此键不含用户名；IPv6 去方括号后统一小写，域名去末尾点。
func knownHostKey(host string, port int) string {
	h := strings.TrimSpace(host)
	h = strings.TrimPrefix(h, "[")
	h = strings.TrimSuffix(h, "]")
	h = strings.ToLower(h)
	if !strings.Contains(h, ":") {
		h = strings.TrimSuffix(h, ".")
	}
	return net.JoinHostPort(h, strconv.Itoa(port))
}

func validFingerprint(v string) bool {
	if !strings.HasPrefix(v, "SHA256:") {
		return false
	}
	rest := v[len("SHA256:"):]
	if rest == "" {
		return false
	}
	for _, c := range rest {
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=') {
			return false
		}
	}
	return true
}

// loadKnownHosts 读取信任库；文件不存在时返回空表。损坏或版本不支持时返回
// 错误而不是静默降级为 TOFU，否则文件损坏会让下一个连接悄悄重新信任任意
// 主机密钥，绕过「指纹变更必须显式确认」的约束。
func loadKnownHosts() (map[string]string, error) {
	path, err := knownHostsPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, fmt.Errorf("failed to read SSH known hosts file %s: %w", path, err)
	}
	var store knownHostsStore
	if err := json.Unmarshal(b, &store); err != nil {
		return nil, fmt.Errorf("SSH known hosts file %s is corrupted: %w", path, err)
	}
	if store.Version != knownHostsVersion {
		return nil, fmt.Errorf("SSH known hosts file %s has unsupported version %d", path, store.Version)
	}
	out := make(map[string]string, len(store.Keys))
	for k, v := range store.Keys {
		if validFingerprint(v) {
			out[k] = v
		}
	}
	return out, nil
}

// saveKnownHosts 用临时文件 + rename 原子写入，避免进程中断留下半截 JSON。
func saveKnownHosts(keys map[string]string) error {
	path, err := knownHostsPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, knownHostsDirPerm); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".ssh_known_hosts-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(knownHostsFilePerm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := json.NewEncoder(tmp).Encode(knownHostsStore{Version: knownHostsVersion, Keys: keys}); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// KnownHosts 返回当前信任库的副本（键为规范化 host:port）。
// 文件损坏时返回空表，只读查询不因此报错；写路径（VerifyHostKey）会显式报错。
func KnownHosts() map[string]string {
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()
	keys, err := loadKnownHosts()
	if err != nil {
		return map[string]string{}
	}
	out := make(map[string]string, len(keys))
	for k, v := range keys {
		out[k] = v
	}
	return out
}

// VerifyHostKey 校验 SSH 主机密钥：显式指纹严格比对，未指定时按 TOFU 自动记住
// 首次指纹，后续指纹变更则拒绝。通过校验的指纹写入共享信任库供各客户端复用。
func VerifyHostKey(host string, port int, explicit string, key ssh.PublicKey) error {
	actual := ssh.FingerprintSHA256(key)
	knownHostsMu.Lock()
	defer knownHostsMu.Unlock()
	keys, err := loadKnownHosts()
	if err != nil {
		return err
	}
	k := knownHostKey(host, port)
	known := keys[k]
	if explicit != "" {
		if subtle.ConstantTimeCompare([]byte(explicit), []byte(actual)) != 1 {
			return fmt.Errorf("SSH host key mismatch; current fingerprint: %s", actual)
		}
		if known != actual {
			keys[k] = actual
			if err := saveKnownHosts(keys); err != nil {
				return fmt.Errorf("failed to save SSH host key: %w", err)
			}
		}
		return nil
	}
	if known == "" {
		keys[k] = actual
		if err := saveKnownHosts(keys); err != nil {
			return fmt.Errorf("failed to save SSH host key: %w", err)
		}
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(known), []byte(actual)) == 1 {
		return nil
	}
	return fmt.Errorf("SSH host key changed; previously trusted: %s; current fingerprint: %s", known, actual)
}
