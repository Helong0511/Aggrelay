// Package metrics 定义并注册阶段 4 的业务指标。
// 指标注册到 Prometheus 默认注册表，由 /metrics 端点统一暴露。
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	authFailures = promauto.NewCounterVec(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "auth",
		Name:      "failures_total",
		Help:      "认证失败次数，按固定原因码分组。",
	}, []string{"reason"})

	rateLimitRejections = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "ratelimit",
		Name:      "rejections_total",
		Help:      "限流拒绝（429）次数。",
	})

	rateLimitUnavailable = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "ratelimit",
		Name:      "unavailable_total",
		Help:      "限流判定失败（503）次数。",
	})

	concurrencyRejections = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "concurrency",
		Name:      "rejections_total",
		Help:      "并发额度耗尽（503）次数。",
	})

	authzDenials = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "authz",
		Name:      "denials_total",
		Help:      "授权拒绝（403）次数。",
	})

	idempotencyReplays = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "idempotency",
		Name:      "replays_total",
		Help:      "幂等键命中已完成记录并重放响应的次数。",
	})

	idempotencyConflicts = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "idempotency",
		Name:      "conflicts_total",
		Help:      "同一幂等键用于不同请求（409）的次数。",
	})

	eventDelivered = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "event",
		Name:      "delivered_total",
		Help:      "Outbox 事件成功投递次数。",
	})

	eventFailed = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "event",
		Name:      "failed_total",
		Help:      "Outbox 事件投递失败（将退避重试）次数。",
	})

	eventDead = promauto.NewCounter(prometheus.CounterOpts{
		Namespace: "aggrelay",
		Subsystem: "event",
		Name:      "dead_total",
		Help:      "Outbox 事件达到重试上限进入死信的次数。",
	})
)

// AuthFailure 记录一次认证失败。reason 只用固定原因码，避免标签基数膨胀。
func AuthFailure(reason string) { authFailures.WithLabelValues(reason).Inc() }

// RateLimitRejected 记录一次限流拒绝（429）。
func RateLimitRejected() { rateLimitRejections.Inc() }

// RateLimitUnavailable 记录一次限流判定失败（503）。
func RateLimitUnavailable() { rateLimitUnavailable.Inc() }

// ConcurrencyRejected 记录一次并发额度耗尽（503）。
func ConcurrencyRejected() { concurrencyRejections.Inc() }

// AuthzDenied 记录一次授权拒绝（403）。
func AuthzDenied() { authzDenials.Inc() }

// IdempotencyReplay 记录一次幂等响应重放。
func IdempotencyReplay() { idempotencyReplays.Inc() }

// IdempotencyConflict 记录一次幂等键复用冲突（409）。
func IdempotencyConflict() { idempotencyConflicts.Inc() }

// EventDelivered 记录一次 Outbox 事件成功投递。
func EventDelivered() { eventDelivered.Inc() }

// EventFailed 记录一次 Outbox 事件投递失败（将退避重试）。
func EventFailed() { eventFailed.Inc() }

// EventDead 记录一次 Outbox 事件进入死信。
func EventDead() { eventDead.Inc() }
