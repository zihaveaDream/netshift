package model

import "testing"

func TestAppearanceAccentWeightDefaultsAndNormalize(t *testing.T) {
	def := AppearanceSettings{}.Normalize()
	if def != (AppearanceSettings{}) {
		t.Fatalf("default appearance changed: %+v", def)
	}
	if def.EffectiveAccent() != AppearanceAccentBlue || def.EffectiveWeight() != AppearanceWeightNormal {
		t.Fatalf("default accent/weight = %q/%q", def.EffectiveAccent(), def.EffectiveWeight())
	}
	if def.EffectiveFont() != AppearanceFontSystem {
		t.Fatalf("default font = %q, want system sans-serif", def.EffectiveFont())
	}

	// 未知值回落到默认，规范默认值在文件中保持省略。
	bogus := AppearanceSettings{Accent: "bogus", Weight: "bogus", Theme: "bogus"}.Normalize()
	if bogus != (AppearanceSettings{}) {
		t.Fatalf("bogus values normalized to %+v", bogus)
	}
	canonical := AppearanceSettings{
		Accent: AppearanceAccentBlue,
		Weight: AppearanceWeightNormal,
		Font:   AppearanceFontSystem,
	}.Normalize()
	if canonical.Accent != "" || canonical.Weight != "" || canonical.Font != AppearanceFontSystem {
		t.Fatalf("canonical values = %+v", canonical)
	}
	if canonical.EffectiveAccent() != AppearanceAccentBlue || canonical.EffectiveWeight() != AppearanceWeightNormal {
		t.Fatalf("canonical effective = %+v", canonical)
	}

	teal := AppearanceSettings{Accent: AppearanceAccentTeal, Weight: AppearanceWeightStrong}.Normalize()
	if teal.Accent != AppearanceAccentTeal || teal.Weight != AppearanceWeightStrong ||
		teal.EffectiveAccent() != AppearanceAccentTeal || teal.EffectiveWeight() != AppearanceWeightStrong {
		t.Fatalf("teal/strong normalized to %+v", teal)
	}
	violet := AppearanceSettings{Accent: AppearanceAccentViolet}.Normalize()
	if violet.Accent != AppearanceAccentViolet || violet.EffectiveAccent() != AppearanceAccentViolet {
		t.Fatalf("violet normalized to %+v", violet)
	}

	// 显式宋体不能再被旧归一化折叠成默认值。
	serif := AppearanceSettings{Font: AppearanceFontSerif}.Normalize()
	if serif.Font != AppearanceFontSerif || serif.EffectiveFont() != AppearanceFontSerif {
		t.Fatalf("explicit serif lost: %+v effective=%q", serif, serif.EffectiveFont())
	}
	if serif.IsDefault() {
		t.Fatal("explicit serif reported as default")
	}
	if !(AppearanceSettings{Theme: AppearanceThemeLight}).Normalize().IsDefault() {
		t.Fatal("explicit light should still be the default look")
	}
	if (AppearanceSettings{Accent: AppearanceAccentTeal}).Normalize().IsDefault() {
		t.Fatal("teal accent reported as default")
	}
	if (AppearanceSettings{Weight: AppearanceWeightStrong}).Normalize().IsDefault() {
		t.Fatal("strong weight reported as default")
	}
}
