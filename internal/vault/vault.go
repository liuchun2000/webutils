// Package vault 是凭据保险库的骨架实现。
// 设计目标：密码 / token / 私钥等敏感数据只在本地落盘，永不出机器。
//
// TODO（后续版本）：
//   - 用 AES-256-GCM 加密，密钥取自 OS keychain（macOS Keychain /
//     Windows Credential Manager / Linux Secret Service）
//   - 或直接委托 OS keychain 存储（推荐）
//   - 当前为明文 JSON 骨架，仅用于打通读写管线，勿存真实凭据
package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Store 是凭据存储的骨架实现。
type Store struct {
	mu   sync.Mutex
	path string
}

type vaultFile struct {
	Items map[string]json.RawMessage `json:"items"`
}

// DefaultPath 返回默认存储路径 ~/.webutils/vault.json。
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".webutils", "vault.json"), nil
}

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return &Store{path: path}, nil
}

func (s *Store) Put(name string, value json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	f.Items[name] = value
	return s.save(f)
}

func (s *Store) Get(name string) (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	v, ok := f.Items[name]
	if !ok {
		return nil, fmt.Errorf("credential %q not found", name)
	}
	return v, nil
}

func (s *Store) Delete(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	delete(f.Items, name)
	return s.save(f)
}

func (s *Store) load() (*vaultFile, error) {
	f := &vaultFile{Items: map[string]json.RawMessage{}}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, f); err != nil {
		return nil, fmt.Errorf("corrupt vault file: %w", err)
	}
	return f, nil
}

func (s *Store) save(f *vaultFile) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}
