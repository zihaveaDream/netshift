package ui

import (
	"github.com/egoist/mygo/ui"

	"netshift/internal/locale"
)

// appearanceLanguagePanel is the language entry on the appearance settings
// page. Selecting a language saves and applies it immediately through the
// shared settings path; if saving fails the previous language stays selected.
func (a *App) appearanceLanguagePanel(c *ui.Context) {
	a.localeEnsureLoaded()
	nsSection(c, "globe", tr("appearance.language.title"), tr("appearance.language.hint"), nil, func() {
		lang := a.Locale.Applied
		ui.RadioGroup(c, func() {
			if ui.Radio(c, &lang, locale.Chinese, tr("appearance.language.zh")).FontSize(bodySize).Changed() {
				_ = a.localeSwitch(locale.Chinese)
			}
			if ui.Radio(c, &lang, locale.English, tr("appearance.language.en")).FontSize(bodySize).Changed() {
				_ = a.localeSwitch(locale.English)
			}
		}).Row().Wrap().Gap(colGap)
		if a.Locale.Err != "" {
			note(c, tr("locale.error_prefix")+a.Locale.Err)
		}
	})
}
