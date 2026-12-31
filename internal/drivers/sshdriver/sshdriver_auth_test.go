package sshdriver

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/liuchun2000/webutils/internal/session"
	"golang.org/x/crypto/ssh"
)

// testSSHServer 是认证测试用的最小 SSH 服务端：支持密码或公钥认证，
// 并对 pty-req / shell 请求回复成功，让 sshdriver.Open 能完整走完握手与建壳。
type testSSHServer struct {
	addr     string
	hostKey  ssh.Signer
	password string
	pubKey   ssh.PublicKey
}

func startTestSSHServer(t *testing.T, password string, pubKey ssh.PublicKey) *testSSHServer {
	t.Helper()
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostKey, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if password != "" && c.User() == "tester" && string(pass) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("password denied")
		},
		PublicKeyCallback: func(c ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if pubKey != nil && c.User() == "tester" && bytes.Equal(key.Marshal(), pubKey.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("public key denied")
		},
	}
	cfg.AddHostKey(hostKey)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				sconn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					_ = c.Close()
					return
				}
				defer sconn.Close()
				go ssh.DiscardRequests(reqs)
				for newCh := range chans {
					if newCh.ChannelType() != "session" {
						_ = newCh.Reject(ssh.UnknownChannelType, "unknown")
						continue
					}
					ch, requests, err := newCh.Accept()
					if err != nil {
						continue
					}
					go func() {
						for req := range requests {
							ok := req.Type == "pty-req" || req.Type == "shell" || req.Type == "window-change"
							if req.WantReply {
								_ = req.Reply(ok, nil)
							}
						}
						_ = ch.Close()
					}()
				}
			}(c)
		}
	}()
	return &testSSHServer{addr: ln.Addr().String(), hostKey: hostKey, password: password, pubKey: pubKey}
}

func (s *testSSHServer) port(t *testing.T) int {
	t.Helper()
	_, p, err := net.SplitHostPort(s.addr)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func (s *testSSHServer) openConfig(t *testing.T, cfg Config) Config {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	cfg.Host = "127.0.0.1"
	cfg.Port = s.port(t)
	cfg.Username = "tester"
	cfg.HostKeyFingerprint = ssh.FingerprintSHA256(s.hostKey.PublicKey())
	return cfg
}

func openWithConfig(t *testing.T, cfg Config) (session.Session, error) {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return New().Open(context.Background(), "auth-test", raw, func(session.Event) {})
}

func mustClientKey(t *testing.T, passphrase string) (pemBytes string, pub ssh.PublicKey) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	pub, err = ssh.NewPublicKey(priv.Public())
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block)), pub
}

func TestPasswordAuth(t *testing.T) {
	srv := startTestSSHServer(t, "secret", nil)
	sess, err := openWithConfig(t, srv.openConfig(t, Config{Password: "secret"}))
	if err != nil {
		t.Fatalf("password auth failed: %v", err)
	}
	_ = sess.Close()
}

func TestPasswordAuthValidation(t *testing.T) {
	srv := startTestSSHServer(t, "secret", nil)
	cfg := srv.openConfig(t, Config{})
	if _, err := openWithConfig(t, cfg); err == nil || !strings.Contains(err.Error(), "password is required") {
		t.Fatalf("empty password error = %v, want password is required", err)
	}
}

func TestPrivateKeyAuth(t *testing.T) {
	privateKey, pub := mustClientKey(t, "")
	srv := startTestSSHServer(t, "", pub)
	sess, err := openWithConfig(t, srv.openConfig(t, Config{
		AuthMethod: "privateKey", PrivateKey: privateKey,
	}))
	if err != nil {
		t.Fatalf("private key auth failed: %v", err)
	}
	_ = sess.Close()
}

func TestEncryptedPrivateKeyAuth(t *testing.T) {
	privateKey, pub := mustClientKey(t, "passphrase")
	srv := startTestSSHServer(t, "", pub)

	sess, err := openWithConfig(t, srv.openConfig(t, Config{
		AuthMethod: "privateKey", PrivateKey: privateKey, PrivateKeyPassphrase: "passphrase",
	}))
	if err != nil {
		t.Fatalf("encrypted key auth failed: %v", err)
	}
	_ = sess.Close()

	cfg := srv.openConfig(t, Config{AuthMethod: "privateKey", PrivateKey: privateKey})
	if _, err := openWithConfig(t, cfg); err == nil || !strings.Contains(err.Error(), "passphrase is required") {
		t.Fatalf("missing passphrase error = %v, want passphrase is required", err)
	}
	cfg = srv.openConfig(t, Config{AuthMethod: "privateKey", PrivateKey: privateKey, PrivateKeyPassphrase: "wrong"})
	if _, err := openWithConfig(t, cfg); err == nil || !strings.Contains(err.Error(), "invalid SSH private key passphrase") {
		t.Fatalf("wrong passphrase error = %v, want invalid passphrase", err)
	}
}

func TestPrivateKeyAuthValidation(t *testing.T) {
	srv := startTestSSHServer(t, "", nil)
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"empty key", Config{AuthMethod: "privateKey"}, "privateKey is required"},
		{"invalid key", Config{AuthMethod: "privateKey", PrivateKey: "not-a-key"}, "failed to parse SSH private key"},
		{"unknown method", Config{AuthMethod: "kerberos"}, "unsupported SSH auth method"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := openWithConfig(t, srv.openConfig(t, tc.cfg))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}
