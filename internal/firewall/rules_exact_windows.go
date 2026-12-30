//go:build windows

package firewall

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unsafe"
)

// CreationClassName 的前缀由同一存储区的完整读数提供。未知布局直接回到全量核对。
// 路径只用于定位；返回规则与每个筛选器还要逐一核实 InstanceID。
func rulesInstancePath(class, prefix, id string) (string, error) {
	field := "PolicyRuleName"
	if class != "MSFT_NetFirewallRule" {
		if !slices.ContainsFunc(rulesFilterCategorySpecs, func(s rulesFilterCategorySpec) bool {
			return s.filterClass == class
		}) {
			return "", errors.New("未知规则或筛选器类型")
		}
		field = "Name"
	}
	if prefix == "" || len(prefix) > 256 || id == "" || len(id) > 200 || strings.ContainsAny(prefix+id, "\x00\r\n") {
		return "", errors.New("该原生标识需要完整枚举")
	}
	key := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(prefix + id)
	return class + `.CreationClassName="` + key + `",` + field + `="",SystemCreationClassName="",SystemName=""`, nil
}

func (s *rulesWmiSession) exactInstance(ctx context.Context, class, prefix, id string, wctx unsafe.Pointer, read func(unsafe.Pointer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := rulesInstancePath(class, prefix, id)
	if err != nil {
		return err
	}
	obj, err := s.getObject(path, wctx)
	if err != nil {
		return err
	}
	defer rulesComRelease(obj)
	return read(obj)
}

// ActiveStore 的 GetObject 和枚举可能给出不同的 PrimaryStatus。
// 活动规则本身按 InstanceID 查询，保留原始状态及完整版本比较。
func activeRuleQuery(id string) (string, error) {
	if id == "" || len(id) > 200 || strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.{}:", r))
	}) >= 0 {
		return "", errors.New("该原生标识需要完整枚举")
	}
	return "SELECT * FROM MSFT_NetFirewallRule WHERE InstanceID = '" + id + "'", nil
}

func (s *rulesWmiSession) exactActiveRule(ctx context.Context, id string, wctx unsafe.Pointer, read func(unsafe.Pointer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	query, err := activeRuleQuery(id)
	if err != nil {
		return err
	}
	lang, err := rulesSysAllocBSTR("WQL")
	if err != nil {
		return err
	}
	defer rulesSysFreeBSTR(lang)
	stmt, err := rulesSysAllocBSTR(query)
	if err != nil {
		return err
	}
	defer rulesSysFreeBSTR(stmt)
	var enum unsafe.Pointer
	hr := rulesComCall(s.svc, 20 /* IWbemServices::ExecQuery */, lang, stmt, rulesWBEMFlagForwardOnly|rulesWBEMFlagReturnImmediately, uintptr(wctx), uintptr(unsafe.Pointer(&enum)))
	if int32(hr) < 0 || enum == nil {
		return rulesHResultErr("定向读取活动规则", hr)
	}
	found := false
	err = rulesEachObject(ctx, "MSFT_NetFirewallRule", enum, func(obj unsafe.Pointer) error {
		if found {
			return errors.New("活动规则原生标识不唯一")
		}
		found = true
		return read(obj)
	})
	if err == nil && !found {
		return errors.New("尚未找到对应活动规则")
	}
	return err
}

// 只接受同一存储区、同一原生键的一对一筛选器。提供器不支持按键读取、
// 关联键不同或缺项时，调用方回到完整枚举和关联类核对。
func rulesExactStore(ctx context.Context, sess *rulesWmiSession, store, id string) (rulesStoreSnapshot, string, error) {
	return rulesReadTarget(ctx, sess, store, id, false)
}

// directActive 只用于独立单项的终态核实，必须同时核对原生活动规则。
// 需要生成下一步预期版本时仍通过枚举查询取得 ActiveStore 的 PrimaryStatus。
func rulesReadTarget(ctx context.Context, sess *rulesWmiSession, store, id string, directActive bool) (rulesStoreSnapshot, string, error) {
	snap := rulesStoreSnapshot{store: store}
	if store != rulesStorePersistent && store != rulesStoreActive {
		return snap, "", errors.New("未知策略存储区")
	}
	if id == "" || len(id) > 200 || strings.ContainsAny(id, "\x00\r\n") {
		return snap, "", errors.New("原生标识无效")
	}
	keys, _ := ctx.Value(ruleReadKey{}).(rulePathPrefixes)
	prefix := keys.persistent
	if store == rulesStoreActive {
		prefix = keys.active
	}
	var rel string
	if prefix == "" {
		return snap, "", errors.New("缺少同存储区的对象路径依据")
	}
	wctx, err := rulesNewWmiContext(store)
	if err != nil {
		return snap, "", err
	}
	defer rulesComRelease(wctx)
	readRule := func(obj unsafe.Pointer) error {
		path, _, err := rulesObjPath(obj)
		if err != nil || path == "" {
			return errors.New("规则对象路径缺失")
		}
		prop, err := rulesReadRuleProps(obj)
		if err != nil {
			return err
		}
		if prop.instanceID != id {
			return errors.New("规则原生身份不一致")
		}
		prop.nativeID = id
		snap.rules, rel = []rulesRawRuleProps{prop}, path
		return nil
	}
	if store == rulesStoreActive && !directActive {
		err = sess.exactActiveRule(ctx, id, wctx, readRule)
	} else {
		err = sess.exactInstance(ctx, "MSFT_NetFirewallRule", prefix, id, wctx, readRule)
	}
	if err != nil {
		return snap, "", err
	}
	for i, spec := range rulesFilterCategorySpecs {
		err := sess.exactInstance(ctx, spec.filterClass, prefix, id, wctx, func(obj unsafe.Pointer) error {
			item, err := rulesReadFilterItem(obj, spec.key)
			if err != nil {
				return err
			}
			if item.instanceID != id {
				return fmt.Errorf("%s 筛选器原生身份不一致", spec.key)
			}
			*snap.filters.category(i) = rulesFilterMaps{ok: true, items: map[string][]rulesFilterItem{id: {item}}}
			return nil
		})
		if err != nil {
			return snap, "", err
		}
	}
	return snap, rel, ctx.Err()
}

// 仅为同组中间新增步骤计算预期版本。该版本必须由下一项写前的全量新读数确认，
// 不用于展示、标签关联、整组完成判定或其他事务。
func readCreatedPolicy(ctx context.Context, before Policy, target Rule) (Policy, error) {
	ctx = context.WithValue(ctx, ruleReadKey{}, before.rulePaths)
	var expected Policy
	err := withRulesCOM(ctx, func() error {
		if before.Device == "" || rulesDeviceID() != before.Device {
			return errors.New("设备身份发生变化")
		}
		sess, err := rulesOpenWmiSession()
		if err != nil {
			return err
		}
		defer sess.close()
		pers, _, err := rulesExactStore(ctx, sess, rulesStorePersistent, target.ID.Name)
		if err != nil {
			return err
		}
		act, _, err := rulesExactStore(ctx, sess, rulesStoreActive, target.ID.Name)
		if err != nil {
			return err
		}
		ads, err := rulesReadAdapters()
		if err != nil {
			return err
		}
		if msg := adapterRefsCheck(target.Interfaces, before, Policy{Adapters: ads}); msg != "" {
			return errors.New(msg)
		}
		rules, active := rulesMergeStores(before.Device, pers, act, ads)
		if len(rules) != 1 || len(active) != 1 || !rules[0].Writable ||
			!rules[0].Active || rules[0].Key() != active[0].Key() ||
			!ChangeRuleMatchesTarget(rules[0], target) || !ChangeRuleMatchesTarget(active[0], target) {
			return errors.New("新增规则的持久和活动条件未同时确认")
		}
		expected = before
		expected.Rules = append(slices.Clip(before.Rules), rules[0])
		expected.ActiveRules = append(slices.Clip(before.ActiveRules), active[0])
		expected.Version = rulesPolicyVersion(expected)
		return ctx.Err()
	})
	return expected, err
}
