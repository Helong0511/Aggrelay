package release

import "testing"

func TestManifestValidate(t *testing.T) {
	m := Manifest{
		Code: "ad-platform-pro", Name: "广告平台专业版", CoreVersion: "core-1.0.0",
		Items: []Item{{Code: "user.core", Version: "1.0.0"}, {Code: "file.center", Version: "1.0.0"}},
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	m.Items = append(m.Items, Item{Code: "user.core", Version: "1.0.1"})
	if err := m.Validate(); err == nil {
		t.Fatal("重复模块编码应失败")
	}
}
