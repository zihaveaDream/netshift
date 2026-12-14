package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"netshift/internal/model"
	"netshift/internal/recommend"
)

func (a *App) presetRecommendToggleLabel() string {
	if a.Pre.RecOpen {
		return "收起推荐"
	}
	return "环境推荐"
}

func (a *App) togglePresetRecommendations() {
	a.Pre.RecOpen = !a.Pre.RecOpen
	if a.Pre.RecOpen {
		a.ensureProfilePrefs()
		a.ensureRecommendations()
		if _, err := a.computeRecommendations(time.Now()); err != nil {
			a.setStatus("✗ 读取本机环境失败，无法计算推荐：" + err.Error())
			return
		}
		a.setStatus("已打开环境推荐：选择推荐方案只载入编辑器，应用仍需预览确认")
	}
}

// recommendationSelect loads a recommended profile into the presets editor.
// It never applies anything: the existing 应用以上配置 button still builds
// the plan and asks for confirmation before any system write.
func (a *App) recommendationSelect(profile string) {
	p := a.profileNamed(profile)
	if p == nil {
		a.setStatus("✗ 推荐方案「" + profile + "」已不存在，未载入")
		return
	}
	a.loadIntoEditor(*p)
	a.setStatus("✓ 已载入推荐方案 " + profile + "，点「应用以上配置」后仍会先预览并确认")
}

func (a *App) recommendationEnvForAction(action string) (recommend.EnvironmentIdentity, bool) {
	env, err := a.recommendationIdentity()
	if err != nil {
		a.Pre.RecErrLive = err.Error()
		a.setStatus("✗ 读取本机环境失败，未" + action + "：" + err.Error())
		return recommend.EnvironmentIdentity{}, false
	}
	if env.Normalized().Empty() {
		a.setStatus("✗ 当前环境没有可识别的本机标识（网卡 GUID、地址、网关、SSID 或 DNS 后缀），未" + action)
		return recommend.EnvironmentIdentity{}, false
	}
	return env, true
}

// recommendationBind stores the binding of profile to the current local
// environment in the recommendations namespace.
func (a *App) recommendationBind(profile string) {
	if a.profileNamed(profile) == nil {
		a.setStatus("✗ 方案「" + profile + "」已不存在，未绑定")
		return
	}
	env, ok := a.recommendationEnvForAction("绑定")
	if !ok {
		return
	}
	a.ensureRecommendations()
	next := a.Pre.Rec.Clone()
	binding := recommend.BindingFor(profile, env, time.Now())
	if !next.Bind(binding) {
		a.setStatus("方案 " + profile + " 已绑定当前环境")
		return
	}
	a.saveRecommendations(next, "✓ 已绑定方案 "+profile+" 到当前环境")
}

// recommendationIgnore hides the profile's recommendation for the current
// environment signature until the ignore record is deleted.
func (a *App) recommendationIgnore(profile string) {
	env, ok := a.recommendationEnvForAction("忽略")
	if !ok {
		return
	}
	a.ensureRecommendations()
	next := a.Pre.Rec.Clone()
	key := recommend.StorageKey(env)
	if !next.Ignore(profile, key, time.Now()) {
		a.setStatus("方案 " + profile + " 已忽略当前环境")
		return
	}
	a.saveRecommendations(next, "已忽略方案 "+profile+" 在当前环境的推荐（可在已忽略列表删除）")
}

func (a *App) recommendationDeleteBinding(profile, envKey string) {
	a.ensureRecommendations()
	next := a.Pre.Rec.Clone()
	if !next.DeleteBinding(profile, envKey) {
		a.setStatus("没有找到方案 " + profile + " 的对应绑定")
		return
	}
	a.saveRecommendations(next, "✓ 已删除方案 "+profile+" 的绑定")
}

func (a *App) recommendationDeleteIgnore(profile, envKey string) {
	a.ensureRecommendations()
	next := a.Pre.Rec.Clone()
	if !next.DeleteIgnore(profile, envKey) {
		a.setStatus("没有找到方案 " + profile + " 的对应忽略记录")
		return
	}
	a.saveRecommendations(next, "✓ 已删除方案 "+profile+" 的忽略记录")
}

// recommendationDeleteRecord is the candidate's 删除记录 action: it removes
// the profile's binding or ignore record for the current environment.
func (a *App) recommendationDeleteRecord(profile string) {
	env, ok := a.recommendationEnvForAction("删除")
	if !ok {
		return
	}
	key, legacy := recommend.StorageKey(env), recommend.EnvironmentKey(env)
	a.ensureRecommendations()
	next := a.Pre.Rec.Clone()
	if next.DeleteBinding(profile, key) || next.DeleteBinding(profile, legacy) {
		a.saveRecommendations(next, "✓ 已删除方案 "+profile+" 的绑定")
		return
	}
	if next.DeleteIgnore(profile, key) || next.DeleteIgnore(profile, legacy) {
		a.saveRecommendations(next, "✓ 已删除方案 "+profile+" 的忽略记录")
		return
	}
	a.setStatus("方案 " + profile + " 在当前环境没有可删除的绑定或忽略记录")
}

func recommendationEnvSummary(env recommendationEnvironment) string {
	id := recommend.EnvironmentIdentity{
		GUID: env.GUID, SSID: env.SSID, DNSSuffix: env.DNSSuffix,
		IPv4:     append([]string(nil), env.IPv4...),
		Masks:    append([]string(nil), env.Masks...),
		Gateways: append([]string(nil), env.Gateways...),
	}
	var parts []string
	if id.Normalized().GUID != "" {
		parts = append(parts, "网卡 GUID "+id.Normalized().GUID)
	}
	if strings.TrimSpace(id.SSID) != "" {
		parts = append(parts, "SSID "+strings.TrimSpace(id.SSID))
	}
	if subnets := id.Subnets(); len(subnets) > 0 {
		parts = append(parts, "网段 "+strings.Join(subnets, "、"))
	}
	if len(id.Gateways) > 0 {
		parts = append(parts, "网关 "+strings.Join(id.Gateways, "、"))
	}
	if strings.TrimSpace(id.DNSSuffix) != "" {
		parts = append(parts, "DNS 后缀 "+strings.TrimSpace(id.DNSSuffix))
	}
	if len(parts) == 0 {
		return "未识别到本机环境标识"
	}
	return strings.Join(parts, " · ")
}

// presetRecommendPanel draws the recommendations, bindings and ignored
// records inside the presets editor. Selection loads the editor only; all
// system changes still go through 应用以上配置 and its preview dialog.
func (a *App) presetRecommendPanel(c *ui.Context) {
	a.ensureProfilePrefs()
	a.ensureRecommendations()
	res, err := a.computeRecommendations(time.Now())
	ui.Column(c).Gap(rowGap).Padding(10).Background(colSurfaceSubtle).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
		ui.Row(c).Height(26).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "环境推荐").FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
			ui.Spacer(c).Grow(1)
			quickChip(c, "刷新推荐", a.busyNow(), func() {
				if _, err := a.computeRecommendations(time.Now()); err != nil {
					a.setStatus("✗ 读取本机环境失败，无法计算推荐：" + err.Error())
					return
				}
				a.setStatus("✓ 已重新计算环境推荐")
			})
		})
		if a.Pre.PrefsErr != "" {
			note(c, "预设偏好读取/保存问题："+a.Pre.PrefsErr)
		}
		if a.Pre.RecErr != "" {
			note(c, "推荐记录读取/保存问题："+a.Pre.RecErr)
		}
		if err != nil {
			note(c, "读取本机环境失败，未生成推荐："+err.Error())
			return
		}
		hint(c, "当前环境："+recommendationEnvSummary(a.Pre.RecEnv))
		hint(c, "推荐只给出匹配依据；点「选择方案」只载入编辑器，应用仍走现有预览与确认，不会直接写系统。")
		a.presetRecommendLocalPanel(c)

		if len(res.Candidates) == 0 {
			hint(c, "当前环境下没有匹配的推荐方案。")
		} else {
			for _, item := range res.Candidates {
				item := item
				ui.Column(c).Gap(2).Padding(6).Background(colSurface).Border(1, colBorderSoft).Radius(ctrlRadius).Children(func() {
					title := fmt.Sprintf("%s（匹配分 %d）", item.ProfileName, item.Score)
					if item.Bound {
						title += " · 已绑定"
					}
					ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, title).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
						ui.Spacer(c).Grow(1)
						quickChip(c, "选择方案", a.busyNow(), func() { a.recommendationSelect(item.ProfileName) })
						quickChip(c, "绑定当前环境", a.busyNow(), func() { a.recommendationBind(item.ProfileName) })
						quickChip(c, "忽略推荐", a.busyNow(), func() { a.recommendationIgnore(item.ProfileName) })
						dangerChip(c, "删除记录", a.busyNow(), func() { a.recommendationDeleteRecord(item.ProfileName) })
					})
					ui.Text(c, "匹配依据："+formatRecommendationReasons(item.Reasons)).FontSize(hintSize).TextColor(colTextMuted)
				})
			}
		}

		if len(a.Pre.Rec.Bindings) > 0 {
			ui.Text(c, fmt.Sprintf("已绑定（%d）", len(a.Pre.Rec.Bindings))).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
			for _, b := range a.Pre.Rec.Bindings {
				b := b
				ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, recommendationBindingText(b)).FontSize(hintSize).TextColor(colTextMuted).Grow(1).SingleLine().Ellipsis("…").MinWidth(0)
					quickChip(c, "删除绑定", a.busyNow(), func() { a.recommendationDeleteBinding(b.ProfileName, b.EnvironmentKey) })
				})
			}
		}
		if len(a.Pre.Rec.Ignored) > 0 {
			ui.Text(c, fmt.Sprintf("已忽略（%d）", len(a.Pre.Rec.Ignored))).FontSize(bodySize).FontWeight(weightHeading).TextColor(colText).SingleLine()
			for _, ig := range a.Pre.Rec.Ignored {
				ig := ig
				ui.Row(c).Height(24).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "已忽略："+ig.ProfileName+" · "+ig.At.Local().Format("2006-01-02 15:04")).FontSize(hintSize).TextColor(colTextMuted).Grow(1).SingleLine().Ellipsis("…").MinWidth(0)
					quickChip(c, "删除忽略", a.busyNow(), func() { a.recommendationDeleteIgnore(ig.ProfileName, ig.EnvironmentKey) })
				})
			}
		}
	})
	ui.Divider(c)
}

func recommendationBindingText(b model.RecommendationBinding) string {
	return bindingLine(b.ProfileName, b.EnvironmentKey, b.GUID, b.SSID, b.DNSSuffix, b.Subnet, b.Gateway)
}

// recommendationBindingTextValue formats a binding record for the panel.
func bindingLine(bindingProfile, envKey, guid, ssid, suffix, subnet, gateway string) string {
	parts := []string{"方案 " + bindingProfile + " →"}
	var id []string
	if guid != "" {
		id = append(id, "GUID "+guid)
	}
	if ssid != "" {
		id = append(id, "Wi-Fi 名称")
	}
	if suffix != "" {
		id = append(id, "DNS 后缀")
	}
	if subnet != "" {
		id = append(id, "网段 "+subnet)
	}
	if gateway != "" {
		id = append(id, "网关 "+gateway)
	}
	if len(id) == 0 {
		id = append(id, envKey)
	}
	return strings.Join(parts, " ") + " " + strings.Join(id, " · ")
}
