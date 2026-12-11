package builtin

import (
	"testing"

	"aggrelay/internal/profile"
)

func TestBuildAllFeatures(t *testing.T) {
	features := profile.Features{
		Registration: true, Files: true, ChunkedUpload: true,
		Tasks: true, Events: true, Webhooks: true, Notifications: true,
	}
	reg, enabled, err := Build(features)
	if err != nil {
		t.Fatal(err)
	}
	if len(reg.List()) != 15 {
		t.Fatalf("期望 15 个内置模块，实际 %d", len(reg.List()))
	}
	if len(enabled) != 15 {
		t.Fatalf("全功能应启用 15 个模块，实际 %d", len(enabled))
	}
}

func TestBuildL1LikeFeatures(t *testing.T) {
	features := profile.Features{
		Registration: true, Files: true, ChunkedUpload: false,
		Tasks: false, Events: false, Webhooks: false, Notifications: false,
	}
	_, enabled, err := Build(features)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range enabled {
		switch code {
		case CodeFileChunked, CodeTaskCenter, CodeEventCenter, CodeWebhookCenter, CodeNotifyCenter:
			t.Fatalf("L1 功能集不应启用 %s", code)
		}
	}
}

func TestChunkedRequiresFiles(t *testing.T) {
	// 人为构造非法组合：分片开、文件关——EnabledCodes 不会这么做，
	// 但 Registry 必须能拒绝缺依赖。
	reg, err := NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if err := reg.ValidateEnabled([]string{CodeUserCore, CodeFileChunked}); err == nil {
		t.Fatal("file.chunked 缺 file.center 应失败")
	}
}

func TestStatusListMarksRuntime(t *testing.T) {
	list, err := StatusList(profile.Features{Files: true})
	if err != nil {
		t.Fatal(err)
	}
	var fileOn, taskOn bool
	for _, item := range list {
		if item.Code == CodeFileCenter {
			fileOn = item.RuntimeEnabled
		}
		if item.Code == CodeTaskCenter {
			taskOn = item.RuntimeEnabled
		}
	}
	if !fileOn || taskOn {
		t.Fatalf("Files 开启时 file.center 应启用、task.center 应关闭")
	}
}
