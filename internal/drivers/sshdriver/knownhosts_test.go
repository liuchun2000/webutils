package sshdriver

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

func testPublicKey(t *testing.T, seed byte) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{seed}, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

func useTempKnownHosts(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, ".webutils", "ssh_known_hosts.json")
	old := knownHostsPath
	knownHostsPath = func() (string, error) { return path, nil }
	t.Cleanup(func() { knownHostsPath = old })
	return path
}

func readStoredKeys(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var store knownHostsStore
	if err := json.Unmarshal(b, &store); err != nil {
		t.Fatal(err)
	}
	return store.Keys
}

func TestVerifyHostKeyTofuAndChange(t *testing.T) {
	path := useTempKnownHosts(t)
	keyA := testPublicKey(t, 1)
	keyB := testPublicKey(t, 2)
	fpA := ssh.FingerprintSHA256(keyA)
	fpB := ssh.FingerprintSHA256(keyB)

	if err := VerifyHostKey("Example.COM.", 22, "", keyA); err != nil {
		t.Fatalf("first connect: %v", err)
	}
	if got := readStoredKeys(t, path)["example.com:22"]; got != fpA {
		t.Fatalf("stored fingerprint = %q, want %q", got, fpA)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != knownHostsFilePerm {
			t.Fatalf("file perm = %o, want %o", info.Mode().Perm(), knownHostsFilePerm)
		}
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm() != knownHostsDirPerm {
			t.Fatalf("dir perm = %o, want %o", dirInfo.Mode().Perm(), knownHostsDirPerm)
		}
	}
	if err := VerifyHostKey("example.com", 22, "", keyA); err != nil {
		t.Fatalf("same fingerprint: %v", err)
	}
	err := VerifyHostKey("example.com", 22, "", keyB)
	if err == nil || !strings.Contains(err.Error(), "host key changed") || !strings.Contains(err.Error(), fpA) || !strings.Contains(err.Error(), fpB) {
		t.Fatalf("changed fingerprint error = %v, want old and new fingerprints", err)
	}
	if got := readStoredKeys(t, path)["example.com:22"]; got != fpA {
		t.Fatalf("rejected change overwrote stored fingerprint: %q", got)
	}
	// 用户确认新指纹后显式传入，校验通过并更新信任库。
	if err := VerifyHostKey("example.com", 22, fpB, keyB); err != nil {
		t.Fatalf("confirmed new fingerprint: %v", err)
	}
	if got := readStoredKeys(t, path)["example.com:22"]; got != fpB {
		t.Fatalf("stored fingerprint = %q, want %q", got, fpB)
	}
}

func TestVerifyHostKeyExplicit(t *testing.T) {
	path := useTempKnownHosts(t)
	key := testPublicKey(t, 3)
	fp := ssh.FingerprintSHA256(key)
	other := ssh.FingerprintSHA256(testPublicKey(t, 4))

	if err := VerifyHostKey("host", 2222, other, key); err == nil || !strings.Contains(err.Error(), "host key mismatch") || !strings.Contains(err.Error(), fp) {
		t.Fatalf("mismatch error = %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("rejected explicit fingerprint created trust store: %v", err)
	}
	if err := VerifyHostKey("host", 2222, fp, key); err != nil {
		t.Fatalf("explicit matching fingerprint: %v", err)
	}
	if got := readStoredKeys(t, path)["host:2222"]; got != fp {
		t.Fatalf("stored fingerprint = %q, want %q", got, fp)
	}
	if err := VerifyHostKey("host", 2222, "", key); err != nil {
		t.Fatalf("subsequent TOFU: %v", err)
	}
}

func TestKnownHostKeyNormalization(t *testing.T) {
	cases := []struct {
		host string
		port int
		want string
	}{
		{"Example.COM.", 22, "example.com:22"},
		{"  EXAMPLE.com  ", 2222, "example.com:2222"},
		{"[2001:DB8::1]", 22, "[2001:db8::1]:22"},
		{"2001:db8::1", 2200, "[2001:db8::1]:2200"},
	}
	for _, tt := range cases {
		if got := knownHostKey(tt.host, tt.port); got != tt.want {
			t.Errorf("knownHostKey(%q, %d) = %q, want %q", tt.host, tt.port, got, tt.want)
		}
	}
}

func TestKnownHostsCorruptFileAndCopy(t *testing.T) {
	path := useTempKnownHosts(t)
	if err := os.MkdirAll(filepath.Dir(path), knownHostsDirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version":1,"keys":broken`), knownHostsFilePerm); err != nil {
		t.Fatal(err)
	}
	keys := KnownHosts()
	if len(keys) != 0 {
		t.Fatalf("corrupt file returned keys: %v", keys)
	}
	key := testPublicKey(t, 5)
	// 损坏的信任库必须显式报错，不能静默降级为 TOFU 重新信任任意主机密钥。
	if err := VerifyHostKey("host", 22, "", key); err == nil || !strings.Contains(err.Error(), "corrupted") {
		t.Fatalf("VerifyHostKey with corrupt store error = %v, want corrupted-file error", err)
	}
	// 修复文件后可正常 TOFU 写入，且 KnownHosts 返回独立副本。
	if err := os.WriteFile(path, []byte(`{"version":1,"keys":{}}`), knownHostsFilePerm); err != nil {
		t.Fatal(err)
	}
	if err := VerifyHostKey("host", 22, "", key); err != nil {
		t.Fatalf("TOFU after repairing store: %v", err)
	}
	keys = KnownHosts()
	keys["host:22"] = "SHA256:TAMPERED"
	if got := KnownHosts()["host:22"]; got != ssh.FingerprintSHA256(key) {
		t.Fatalf("KnownHosts returned shared map: %q", got)
	}
}

func TestKnownHostsUnsupportedVersionRejected(t *testing.T) {
	path := useTempKnownHosts(t)
	if err := os.MkdirAll(filepath.Dir(path), knownHostsDirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"version":99,"keys":{}}`), knownHostsFilePerm); err != nil {
		t.Fatal(err)
	}
	if err := VerifyHostKey("host", 22, "", testPublicKey(t, 6)); err == nil || !strings.Contains(err.Error(), "unsupported version") {
		t.Fatalf("VerifyHostKey with unsupported version = %v", err)
	}
}
