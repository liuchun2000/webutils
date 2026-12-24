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

// ConfigField 描述驱动 config 中的一个字段，供外部客户端自动发现配置契约。
// Type 取 "string" / "number" / "boolean" / "object" / "array"；object 类型用
// Fields 描述子字段。
type ConfigField struct {
	Name     string        `json:"name"`
	Type     string        `json:"type"`
	Required bool          `json:"required,omitempty"`
	Default  any           `json:"default,omitempty"`
	Enum     []string      `json:"enum,omitempty"`
	Fields   []ConfigField `json:"fields,omitempty"`
}

// Description 是驱动的自描述信息。
type Description struct {
	Name          string        `json:"name"`
	Label         string        `json:"label"`
	Config        []ConfigField `json:"config"`
	SupportsProxy bool          `json:"supportsProxy,omitempty"`
}

// Describer 是可选接口。实现它的驱动通过 drivers.describe 暴露配置字段；
// 前端 Console 仍按各协议定制，不强制由 schema 生成表单。
type Describer interface {
	Describe() Description
}

// ProxyConfigFields 返回统一代理配置对象的字段描述，供各驱动组合到 config 中。
func ProxyConfigFields() ConfigField {
	return ConfigField{
		Name: "proxy", Type: "object",
		Fields: []ConfigField{
			{Name: "type", Type: "string", Default: "socks5h", Enum: []string{"direct", "socks5", "socks5h", "http", "https"}},
			{Name: "host", Type: "string"},
			{Name: "port", Type: "number"},
			{Name: "username", Type: "string"},
			{Name: "password", Type: "string"},
		},
	}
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

// Describe 返回所有驱动的自描述信息，按驱动名排序。未实现 Describer 的驱动
// 仅返回名称与标签，方便外部客户端发现新增协议。
func (r *Registry) Describe() []Description {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Description, 0, len(r.m))
	for name, d := range r.m {
		if desc, ok := d.(Describer); ok {
			info := desc.Describe()
			if info.Name == "" {
				info.Name = name
			}
			out = append(out, info)
		} else {
			out = append(out, Description{Name: name, Label: name})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
