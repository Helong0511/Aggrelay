package profile

import "testing"

func TestNormalizeDefaultsToL2(t *testing.T) {
	for _, raw := range []string{"", "  ", "L2", " l2 "} {
		name, err := Normalize(raw)
		if err != nil {
			t.Fatalf("Normalize(%q) 不应失败: %v", raw, err)
		}
		if name != L2 {
			t.Fatalf("Normalize(%q) 期望 l2，实际 %s", raw, name)
		}
	}
}

func TestNormalizeRejectsUnknownProfile(t *testing.T) {
	if _, err := Normalize("l5"); err == nil {
		t.Fatal("未知档位应返回错误")
	}
}

func TestLimitsScaleMonotonically(t *testing.T) {
	var prev Definition
	for i, name := range Names() {
		cur, err := Get(string(name))
		if err != nil {
			t.Fatalf("读取档位 %s 失败: %v", name, err)
		}
		if cur.Limits.HTTPMaxConns < 1 || cur.Limits.APIDBMaxOpenConns < 1 ||
			cur.Limits.RedisMaxConcurrent < 1 || cur.Limits.MaxInFlight < 1 {
			t.Fatalf("档位 %s 的并发上限必须为正数", name)
		}
		if cur.Limits.MaxInFlight > cur.Limits.HTTPMaxConns {
			t.Fatalf("档位 %s 的 MaxInFlight 不应超过 HTTPMaxConns", name)
		}
		if i > 0 {
			if cur.Limits.HTTPMaxConns < prev.Limits.HTTPMaxConns ||
				cur.Limits.APIDBMaxOpenConns < prev.Limits.APIDBMaxOpenConns ||
				cur.Target.CPUCores < prev.Target.CPUCores {
				t.Fatalf("档位 %s 的资源上限不应低于 %s", name, prev.Name)
			}
		}
		prev = cur
	}
}

func TestL2KeepsOriginalBudgetLimits(t *testing.T) {
	d, err := Get("")
	if err != nil {
		t.Fatalf("默认档位读取失败: %v", err)
	}
	if d.Limits.HTTPMaxConns != 128 || d.Limits.APIDBMaxOpenConns != 32 ||
		d.Limits.RedisMaxConcurrent != 64 || d.Limits.MaxInFlight != 128 ||
		d.Limits.HTTPTimeoutMaxMs != 30000 || d.Limits.MaxRequestBodyBytes != 1<<30 {
		t.Fatalf("L2 必须保持原始 4 核 8G 上限，实际 %+v", d.Limits)
	}
	if d.AllowRemoteDependencies {
		t.Fatal("L2 默认不得允许非回环依赖地址")
	}
	if !d.Features.Files || !d.Features.Events || !d.Features.Tasks ||
		!d.Features.Webhooks || !d.Features.Notifications {
		t.Fatal("L2 默认应启用全部功能")
	}
}

func TestL1TrimsHeavyModules(t *testing.T) {
	d, err := Get("l1")
	if err != nil {
		t.Fatalf("读取 l1 失败: %v", err)
	}
	if d.Features.Events || d.Features.Tasks || d.Features.Webhooks ||
		d.Features.Notifications || d.Features.ChunkedUpload {
		t.Fatal("L1 应关闭重后台模块")
	}
	if !d.Features.Files || !d.Features.Registration {
		t.Fatal("L1 应保留文件中心与注册审批")
	}
	if d.AllowRemoteDependencies {
		t.Fatal("L1 不应允许远程依赖")
	}
}

func TestL3L4AllowRemoteDependencies(t *testing.T) {
	for _, name := range []string{"l3", "l4"} {
		d, err := Get(name)
		if err != nil {
			t.Fatalf("读取 %s 失败: %v", name, err)
		}
		if !d.AllowRemoteDependencies {
			t.Fatalf("%s 应允许组件分离部署", name)
		}
	}
}
