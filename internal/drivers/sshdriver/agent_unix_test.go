//go:build unix

package sshdriver

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// startTestAgent 在 Unix socket 上起一个只用于测试的 ssh-agent。
// socket 路径放在 /tmp 下的短目录，避免 macOS 的 sockaddr_un 长度限制。
func startTestAgent(t *testing.T, withKey bool) (string, ssh.PublicKey) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "wa")
	if err != nil {
		dir = t.TempDir()
	} else {
		t.Cleanup(func() { _ = os.RemoveAll(dir) })
	}
	sock := filepath.Join(dir, "agent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	keyring := agent.NewKeyring()
	var pub ssh.PublicKey
	if withKey {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		if err := keyring.Add(agent.AddedKey{PrivateKey: priv}); err != nil {
			t.Fatal(err)
		}
		pub, err = ssh.NewPublicKey(priv.Public())
		if err != nil {
			t.Fatal(err)
		}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				_ = agent.ServeAgent(keyring, c)
				_ = c.Close()
			}()
		}
	}()
	return sock, pub
}

func TestAgentAuth(t *testing.T) {
	sock, pub := startTestAgent(t, true)
	t.Setenv("SSH_AUTH_SOCK", sock)
	srv := startTestSSHServer(t, "", pub)
	sess, err := openWithConfig(t, srv.openConfig(t, Config{AuthMethod: "agent"}))
	if err != nil {
		t.Fatalf("agent auth failed: %v", err)
	}
	_ = sess.Close()
}

func TestAgentAuthEmptyKeyring(t *testing.T) {
	sock, _ := startTestAgent(t, false)
	t.Setenv("SSH_AUTH_SOCK", sock)
	srv := startTestSSHServer(t, "", nil)
	_, err := openWithConfig(t, srv.openConfig(t, Config{AuthMethod: "agent"}))
	if err == nil || !strings.Contains(err.Error(), "no usable keys") {
		t.Fatalf("empty agent error = %v, want no usable keys", err)
	}
}

func TestAgentAuthUnavailable(t *testing.T) {
	srv := startTestSSHServer(t, "", nil)
	t.Setenv("SSH_AUTH_SOCK", filepath.Join(t.TempDir(), "missing.sock"))
	if _, err := openWithConfig(t, srv.openConfig(t, Config{AuthMethod: "agent"})); err == nil || !strings.Contains(err.Error(), "failed to connect to ssh-agent") {
		t.Fatalf("missing socket error = %v, want failed to connect to ssh-agent", err)
	}
	t.Setenv("SSH_AUTH_SOCK", "")
	if _, err := openWithConfig(t, srv.openConfig(t, Config{AuthMethod: "agent"})); err == nil || !strings.Contains(err.Error(), "SSH_AUTH_SOCK") {
		t.Fatalf("unset socket error = %v, want SSH_AUTH_SOCK", err)
	}
}
