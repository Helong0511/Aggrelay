package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
)

const (
	authFailuresName          = "aggrelay_auth_failures_total"
	rateLimitRejectionsName   = "aggrelay_ratelimit_rejections_total"
	rateLimitUnavailableName  = "aggrelay_ratelimit_unavailable_total"
	concurrencyRejectionsName = "aggrelay_concurrency_rejections_total"
	authzDenialsName          = "aggrelay_authz_denials_total"
	idempotencyReplaysName    = "aggrelay_idempotency_replays_total"
	idempotencyConflictsName  = "aggrelay_idempotency_conflicts_total"
	eventDeliveredName        = "aggrelay_event_delivered_total"
	eventFailedName           = "aggrelay_event_failed_total"
	eventDeadName             = "aggrelay_event_dead_total"
)

func TestCountersIncrement(t *testing.T) {
	// CounterVec 在未创建子序列时不会出现在注册表中，先显式创建。
	authFailures.WithLabelValues("missing_bearer")
	authFailures.WithLabelValues("invalid_token")

	tests := []struct {
		name   string
		metric string
		labels map[string]string
		inc    func()
	}{
		{
			name:   "认证失败 missing_bearer",
			metric: authFailuresName,
			labels: map[string]string{"reason": "missing_bearer"},
			inc:    func() { AuthFailure("missing_bearer") },
		},
		{
			name:   "认证失败 invalid_token",
			metric: authFailuresName,
			labels: map[string]string{"reason": "invalid_token"},
			inc:    func() { AuthFailure("invalid_token") },
		},
		{name: "限流拒绝", metric: rateLimitRejectionsName, inc: RateLimitRejected},
		{name: "限流判定失败", metric: rateLimitUnavailableName, inc: RateLimitUnavailable},
		{name: "并发拒绝", metric: concurrencyRejectionsName, inc: ConcurrencyRejected},
		{name: "授权拒绝", metric: authzDenialsName, inc: AuthzDenied},
		{name: "幂等重放", metric: idempotencyReplaysName, inc: IdempotencyReplay},
		{name: "幂等冲突", metric: idempotencyConflictsName, inc: IdempotencyConflict},
		{name: "事件投递成功", metric: eventDeliveredName, inc: EventDelivered},
		{name: "事件投递失败", metric: eventFailedName, inc: EventFailed},
		{name: "事件进入死信", metric: eventDeadName, inc: EventDead},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := counterValue(t, tc.metric, tc.labels)
			tc.inc()
			if got := counterValue(t, tc.metric, tc.labels); got != before+1 {
				t.Fatalf("指标未按预期自增: before=%v after=%v", before, got)
			}
		})
	}
}

func TestMetricsExposedOnDefaultRegistry(t *testing.T) {
	// 先触发一次采集，保证带标签的 CounterVec 至少产生一个序列。
	AuthFailure("missing_bearer")
	AuthFailure("invalid_token")
	RateLimitRejected()
	RateLimitUnavailable()
	ConcurrencyRejected()
	AuthzDenied()
	IdempotencyReplay()
	IdempotencyConflict()
	EventDelivered()
	EventFailed()
	EventDead()

	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("采集默认注册表失败: %v", err)
	}
	present := make(map[string]bool, len(families))
	for _, family := range families {
		present[family.GetName()] = true
	}

	want := []string{
		authFailuresName,
		rateLimitRejectionsName,
		rateLimitUnavailableName,
		concurrencyRejectionsName,
		authzDenialsName,
		idempotencyReplaysName,
		idempotencyConflictsName,
		eventDeliveredName,
		eventFailedName,
		eventDeadName,
	}
	for _, name := range want {
		if !present[name] {
			t.Errorf("默认注册表缺少指标 %s", name)
		}
	}
}

// counterValue 从默认注册表读取指定计数器的当前值，避免引入 testutil 额外依赖。
func counterValue(t *testing.T, name string, labels map[string]string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("采集默认注册表失败: %v", err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if !matchLabels(metric, labels) {
				continue
			}
			return metric.GetCounter().GetValue()
		}
	}
	t.Fatalf("未找到指标 %s（标签 %v）", name, labels)
	return 0
}

func matchLabels(metric *dto.Metric, want map[string]string) bool {
	for key, value := range want {
		matched := false
		for _, pair := range metric.GetLabel() {
			if pair.GetName() == key && pair.GetValue() == value {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}
	return true
}
