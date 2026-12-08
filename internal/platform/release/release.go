// Package release 定义生产版本（模块精确版本组合）的数据结构。
//
// 生产版本不是 Git 分支，而是不可变的模块版本清单。
// 本阶段仅落地模型与校验入口，发布流程在后续 Sprint 完善。
package release

import (
	"fmt"
	"sort"
)

// Item 是生产版本中的一个模块钉选。
type Item struct {
	Code    string `json:"code"`
	Version string `json:"version"`
}

// Manifest 是不可变生产版本清单。
type Manifest struct {
	Code        string `json:"code"`
	Name        string `json:"name"`
	CoreVersion string `json:"core_version"`
	Items       []Item `json:"items"`
}

// Validate 检查清单基本完整性与模块编码唯一性。
func (m Manifest) Validate() error {
	if m.Code == "" {
		return fmt.Errorf("生产版本编码不能为空")
	}
	if m.Name == "" {
		return fmt.Errorf("生产版本名称不能为空")
	}
	if len(m.Items) == 0 {
		return fmt.Errorf("生产版本至少包含一个模块")
	}
	seen := make(map[string]struct{}, len(m.Items))
	for _, item := range m.Items {
		if item.Code == "" || item.Version == "" {
			return fmt.Errorf("模块钉选必须包含编码与版本")
		}
		if _, ok := seen[item.Code]; ok {
			return fmt.Errorf("生产版本中模块编码重复: %s", item.Code)
		}
		seen[item.Code] = struct{}{}
	}
	return nil
}

// SortedItems 返回按编码排序的副本，便于稳定比较与审计。
func (m Manifest) SortedItems() []Item {
	out := append([]Item(nil), m.Items...)
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}
