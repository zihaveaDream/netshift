package store

import (
	"bytes"
	"encoding/json"
	"strings"

	"netshift/internal/model"
)

// 保留已知分区内其他版本添加的字段。只在同一窗口或同名组合间传递扩展，
// 不把已删除的记录、恢复默认后省略的已知字段重新写回。
func settingsDocument(settings model.Settings, previous []byte) (any, error) {
	if len(previous) == 0 {
		return settings, nil
	}
	raw, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	var before, after map[string]any
	for _, input := range []struct {
		data []byte
		out  *map[string]any
	}{{previous, &before}, {raw, &after}} {
		d := json.NewDecoder(bytes.NewReader(bytes.TrimPrefix(input.data, []byte{0xef, 0xbb, 0xbf})))
		d.UseNumber()
		if err := d.Decode(input.out); err != nil {
			return nil, err
		}
	}
	copyExtensions := func(old, next map[string]any, owned ...string) {
		for _, key := range owned {
			delete(old, key)
		}
		for k, v := range old {
			next[k] = v
		}
	}
	section := func(key string, owned ...string) {
		old, _ := before[key].(map[string]any)
		next, _ := after[key].(map[string]any)
		if next == nil {
			next = make(map[string]any)
		}
		copyExtensions(old, next, owned...)
		if len(next) != 0 {
			after[key] = next
		}
	}
	placement := func(prev, current any) {
		old, _ := prev.(map[string]any)
		if next, ok := current.(map[string]any); ok {
			copyExtensions(old, next, "x", "y", "width", "height", "maximized")
		}
	}
	oldWindows, _ := before["windows"].(map[string]any)
	newWindows, _ := after["windows"].(map[string]any)
	placement(oldWindows["main"], newWindows["main"])
	oldChildren, _ := oldWindows["children"].(map[string]any)
	newChildren, _ := newWindows["children"].(map[string]any)
	for k, v := range newChildren {
		placement(oldChildren[k], v)
	}
	section("windows", "main", "children")
	section("appearance", "theme", "density", "font_scale", "font", "accent", "weight")
	combos := func(doc map[string]any) map[string]map[string]any {
		list, _ := doc["route_wizard_combos"].([]any)
		index := make(map[string]map[string]any, len(list))
		for _, item := range list {
			obj, _ := item.(map[string]any)
			if name, ok := obj["name"].(string); ok {
				index[strings.ToLower(strings.TrimSpace(name))] = obj
			}
		}
		return index
	}
	oldCombos := combos(before)
	for name, next := range combos(after) {
		copyExtensions(oldCombos[name], next, "name", "internet_guid", "business_guid", "networks", "gateway", "remove_default", "updated_at")
	}
	// 未知分区直接回写原始 JSON，不重排嵌套对象或转换数值精度。
	for key, value := range settings.Extra {
		if _, ok := after[key]; ok {
			after[key] = value
		}
	}
	return after, nil
}
