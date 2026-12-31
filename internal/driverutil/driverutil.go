// Package driverutil 提供协议驱动共用的超时上限与事件序列化辅助。
package driverutil

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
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

// ResolveTimeout 把请求里的 timeoutMs 解析为本次操作允许的时长：
// 未指定（<=0）时使用驱动默认值 fallback，超出上限时返回错误。
// 各驱动的默认超时不同，但校验与换算规则统一在这里，避免每处重复。
func ResolveTimeout(timeoutMs int, fallback time.Duration) (time.Duration, error) {
	if err := ValidateTimeoutMs(timeoutMs); err != nil {
		return 0, err
	}
	if timeoutMs <= 0 {
		return fallback, nil
	}
	return time.Duration(timeoutMs) * time.Millisecond, nil
}

// DetachedTimeout 返回一个不受父 ctx 取消与 deadline 影响的限时 ctx。
// 网关给每次 RPC 的 ctx 带 120s 上限且调用返回后立即取消；TCP/UDP 拨号等
// 单次操作允许用户设置更长 timeoutMs，必须在关闭父取消的前提下自行计时。
// 调用方负责调用返回的 cancel 释放计时器。
func DetachedTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), d)
}
