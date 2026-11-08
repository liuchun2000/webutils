package session

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

// Driver 是协议驱动的统一入口。
// 新增一种协议 = 实现一个 Driver 并调用 Register，其余管线代码零改动。
type Driver interface {
	// Name 返回协议标识，如 "http" / "ssh" / "mqtt"。
	Name() string
	// Open 用配置创建一个会话。
	// emit 是驱动回推事件的回调（response / message / error 等）。
	Open(ctx context.Context, id string, cfg json.RawMessage, emit EventHandler) (Session, error)
}

// Registry 是驱动注册表（进程内插件机制）。
type Registry struct {
	mu sync.RWMutex
	m  map[string]Driver
}

func NewRegistry() *Registry {
	return &Registry{m: make(map[string]Driver)}
}

func (r *Registry) Register(d Driver) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[d.Name()] = d
}

func (r *Registry) Get(name string) (Driver, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.m[name]
	if !ok {
		return nil, fmt.Errorf("driver %q not registered", name)
	}
	return d, nil
}

func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.m))
	for n := range r.m {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
