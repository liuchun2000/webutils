// Package driverutil 提供协议驱动共用的超时上限与事件序列化辅助。
package driverutil

import (
	"encoding/json"
	"fmt"
)

// MaxTimeoutMs 是请求超时参数的上限（1 小时），与前端的超时提示保持一致。
const MaxTimeoutMs = 3_600_000

// EventJSON 把事件载荷序列化为 JSON；驱动构造的载荷均为可序列化结构，
// 序列化失败时回退为一条错误载荷，避免事件通道中断。
func EventJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{"message":"marshal error"}`)
	}
	return b
}

// ValidateTimeoutMs 校验请求携带的 timeoutMs；<=0 表示使用驱动的默认超时。
func ValidateTimeoutMs(timeoutMs int) error {
	if timeoutMs > MaxTimeoutMs {
		return fmt.Errorf("timeoutMs must not exceed %d", MaxTimeoutMs)
	}
	return nil
}
