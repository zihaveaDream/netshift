package ui

import (
	"github.com/egoist/mygo/ui"

	"netshift/internal/assets"
	"netshift/internal/locale"
)

func nsLabel(zh, en string) string {
	if currentUILanguage() == locale.English {
		return en
	}
	return zh
}

// 图标路径来自交互稿 docs/v0.2.0-ui-demo.html，启动时解析一次。
func nsPath(d string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="black" stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8"><path d="` + d + `"/></svg>`))
}

var nsGlyphs = map[string]*ui.SVG{
	"info":     nsPath("M22 12a10 10 0 1 1-20 0a10 10 0 1 1 20 0M12 7h.01M11 11h1v6m-1.5 0h3"),
	"help":     nsPath("M22 12a10 10 0 1 1-20 0a10 10 0 1 1 20 0M9 9a3 3 0 0 1 6 0c0 2-3 2.5-3 4.5M12 17h.01"),
	"gear":     nsPath("M9.7 2h4.6l.5 2.7 2 .9 2.3-1.5 3 4-2 1.9.1 2.8 2 1.6-2.5 4.2-2.7-1-2.2 1.5-.4 2.9H9.6l-.4-2.9L7 17.6l-2.7 1-2.5-4.2 2-1.6.1-2.8-2-1.9 3-4 2.3 1.5 2-.9zM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0Z"),
	"power":    nsPath("M12 2v10M6 5a9 9 0 1 0 12 0"),
	"network":  nsPath("M8 3h8v6H8zM3 15h7v6H3zM14 15h7v6h-7zM12 9v3M6.5 15v-3h11v3"),
	"layers":   nsPath("m12 3 10 5-10 5L2 8zM2 12l10 5 10-5M2 16l10 5 10-5"),
	"history":  nsPath("M3 4v5h5M3 9a9 9 0 1 1 .5 7M12 7v5l3 2"),
	"box":      nsPath("M3 8h18a1 1 0 0 1 1 1v10a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1V9a1 1 0 0 1 1-1ZM8 8V5q0-1 1-1h6q1 0 1 1v3M2 13h20M8 12v3M16 12v3"),
	"moon":     nsPath("M21 13.5A9.4 9.4 0 0 1 10.5 3 9.25 9.25 0 1 0 21 13.5Z"),
	"sun":      nsPath("M17 12a5 5 0 1 1-10 0 5 5 0 1 1 10 0M12 2v2M12 20v2M2 12h2m16 0h2M5 5l1.4 1.4M17.6 17.6 19 19M19 5l-1.4 1.4M6.4 17.6 5 19"),
	"palette":  nsPath("M12 3a9 9 0 1 0 0 18c2 0 2-1.5 1.4-2.6-.8-1.6-.1-3.4 2.1-3.4H18a4 4 0 0 0 4-4c0-4-4.2-8-10-8ZM7 13h.6M8.5 9h.6M12.5 7h.6M16.6 9h.6"),
	"up":       nsPath("m6 15 6-6 6 6"),
	"star":     nsPath("m12 3 2.9 5.9 6.5.9-4.7 4.6 1.1 6.5-5.8-3.1-5.8 3.1 1.1-6.5-4.7-4.6 6.5-.9Z"),
	"pinTop":   nsPath("M5 4h14M12 8v13M6 14l6-6 6 6"),
	"down":     nsPath("m6 9 6 6 6-6"),
	"right":    nsPath("m9 6 6 6-6 6"),
	"arrow":    nsPath("M4 12h16m-6-6 6 6-6 6"),
	"port":     nsPath("M4 3h16q1 0 1 1v16q0 1-1 1H4q-1 0-1-1V4q0-1 1-1Zm3 4h10v7h-3v3h-4v-3H7zM10 7v3M14 7v3"),
	"wifi":     nsPath("M2 8a16 16 0 0 1 20 0M5.5 12a10.5 10.5 0 0 1 13 0M9 16a5 5 0 0 1 6 0M11.8 20h.4"),
	"speed":    nsPath("M3.2 18a10 10 0 1 1 17.6 0zM12 14l4-5M6 13h.5M8 8l.3.4M12 6v.5M18 13h-.5"),
	"copy":     nsPath("M10 9h9q2 0 2 2v8q0 2-2 2h-9q-2 0-2-2v-8q0-2 2-2ZM15 6V5q0-2-2-2H5Q3 3 3 5v8q0 2 2 2"),
	"refresh":  nsPath("M20 5v5h-5M4 19v-5h5M4 9a8.5 8.5 0 0 1 16 1M20 15a8.5 8.5 0 0 1-16-1"),
	"building": nsPath("M2 21h20M5 21V4q0-1 1-1h8q1 0 1 1v17M15 9h4q1 0 1 1v11M8.5 7h.4m2.4 0h.4m-3.2 4h.4m2.4 0h.4M9 21v-5h2v5"),
	"server":   nsPath("M5 3h14q2 0 2 2v3q0 2-2 2H5q-2 0-2-2V5q0-2 2-2Zm0 11h14q2 0 2 2v3q0 2-2 2H5q-2 0-2-2v-3q0-2 2-2ZM7 6.5h1M7 17.5h1"),
	"globe":    nsPath("M21.5 12a9.5 9.5 0 1 1-19 0 9.5 9.5 0 0 1 19 0ZM2.5 12h19M12 2.5c5.4 4.8 5.4 14.2 0 19-5.4-4.8-5.4-14.2 0-19Z"),
	"paste":    nsPath("M8 5H6q-2 0-2 2v12q0 2 2 2h12q2 0 2-2V7q0-2-2-2h-2M9 3h6q1 0 1 1v2q0 1-1 1H9q-1 0-1-1V4q0-1 1-1ZM8 12h8m-8 4h5"),
	"sliders":  nsPath("M3 6h5m4 0h9M3 12h11m4 0h3M3 18h3m4 0h11M12 6a2 2 0 1 1-4 0 2 2 0 1 1 4 0ZM18 12a2 2 0 1 1-4 0 2 2 0 1 1 4 0ZM10 18a2 2 0 1 1-4 0 2 2 0 1 1 4 0Z"),
	"rotate":   nsPath("M3.5 4v6H9M3.5 10a8.7 8.7 0 1 1 1 7"),
	"undo":     nsPath("M3 10h11a6 6 0 0 1 0 12h-4M9 4l-6 6 6 6"),
	"save":     nsPath("M5 3h11l5 5v11q0 2-2 2H5q-2 0-2-2V5q0-2 2-2ZM8 3v6h7V3M7 21v-7h10v7"),
	"shield":   nsPath("m12 2 8 3v7q0 6-8 10-8-4-8-10V5zM9 12l2 2 4-4"),
	"split":    nsPath("M5 4h14q2 0 2 2v12q0 2-2 2H5q-2 0-2-2V6q0-2 2-2ZM12 4v16"),
	"keys":     nsPath("M4 5h16q2 0 2 2v10q0 2-2 2H4q-2 0-2-2V7q0-2 2-2ZM6 9h.1M10 9h.1M14 9h.1M18 9h.1M6 12h.1M10 12h.1M14 12h.1M18 12h.1M8 15.5h8"),
	"enter":    nsPath("M20 5v8H4m6-6-6 6 6 6"),
	"close":    nsPath("m6 6 12 12M6 18 18 6"),
	"check":    nsPath("m4 12 5 5L20 6"),
	"search":   nsPath("M17 10a7 7 0 1 1-14 0 7 7 0 0 1 14 0Zm-2 5 6 6"),
	"plus":     nsPath("M5 12h14M12 5v14"),
	"flash":    nsPath("m14 2-11 12h8l-1 8 11-13h-8z"),
	"settings": nsPath("m4 18 10-10a5 5 0 0 1 6-6l-3 3 2 2 3-3a5 5 0 0 1-6 6L6 20a1.5 1.5 0 0 1-2-2Z"),
	"clock":    nsPath("M21.5 12a9.5 9.5 0 1 1-19 0 9.5 9.5 0 0 1 19 0ZM12 7v5l3 2"),
	"pin":      nsPath("M19 10c0 5-7 12-7 12S5 15 5 10a7 7 0 1 1 14 0ZM14.5 10a2.5 2.5 0 1 1-5 0 2.5 2.5 0 1 1 5 0Z"),
	"monitor":  nsPath("M4 3h16q2 0 2 2v10q0 2-2 2H4q-2 0-2-2V5q0-2 2-2ZM8 21h8m-4-4v4"),
	"calc":     nsPath("M6 2h12q1 0 1 1v18q0 1-1 1H6q-1 0-1-1V3q0-1 1-1ZM8 7h8M9 11h.1M12 11h.1M15 11h.1M9 14h.1M12 14h.1M15 14v3M9 17h.1M12 17h.1"),
	"alert":    nsPath("M12 3 2 20h20zM12 9v5m0 3h.01"),
}

var networkLogo = func() ui.ImageSource {
	logo, err := ui.DecodeImage(assets.IconPNG)
	if err != nil {
		panic(err)
	}
	return logo
}()

func nsIcon(c *ui.Context, name string, size float32, color ui.Color) ui.Element {
	svg := nsGlyphs[name]
	if svg == nil {
		panic("未定义的图标: " + name)
	}
	return ui.Icon(c, svg).Size(size, size).Shrink(0).TextColor(color)
}

// 地址、DNS 和快填使用同一条标签、输入和操作列基线。
type formGrid struct {
	label, gap, action float32
}

func networkFormGrid(innerWidth float32) formGrid {
	switch {
	case innerWidth >= 570:
		return formGrid{label: localeWidth(104, 112), gap: 14, action: 116}
	case innerWidth >= 475:
		return formGrid{label: localeWidth(92, 100), gap: 11, action: 104}
	case innerWidth >= 360:
		return formGrid{label: localeWidth(78, 88), gap: 8, action: 92}
	default:
		return formGrid{label: localeWidth(72, 78), gap: 6, action: 76}
	}
}

func nsCard(c *ui.Context) ui.Element {
	return ui.Column(c).Background(colSurface).Border(1, colBorderSoft).Radius(cardRadius).Clip().Shadow(0, 1, 3, 0, colShadow)
}

func nsAction(c *ui.Context, glyph, label string, click func()) ui.Element {
	b := ui.ButtonBase(c).Height(28).PaddingX(5).Radius(6).Gap(5).AlignItems(ui.Center).Justify(ui.Center)
	if b.Hovered() {
		b = b.Background(colSurfaceHover)
	}
	if b.Pressed() {
		b = b.Background(colSurfacePressed)
	}
	if label != "" {
		b = b.Label(label)
	}
	if click != nil {
		b = b.OnClick(click)
	}
	return trackDialogControl(c, b).TextColor(colLabel).Children(func() {
		if glyph != "" {
			ui.Icon(c, nsGlyphs[glyph]).Size(16, 16).Shrink(0)
		}
		if label != "" {
			ui.Text(c, label).FontSize(bodySize - 1).SingleLine().MinWidth(0).Ellipsis("…")
		}
	})
}

func nsCover(c *ui.Context, height float32) ui.Element {
	base := colPrimary
	if activePalette.Dark {
		base = base.Mix(ui.Hex("#112863"), .24)
	}
	return ui.Column(c).Height(height).Shrink(0).Clip().
		Gradient(base.Mix(ui.Hex("#02164f"), .28), base.Mix(ui.Hex("#64cdff"), .19), 110).
		Draw(func(p *ui.Painter, r ui.Rect) {
			var line ui.Path
			for i := 0; i < 12; i++ {
				t := float32(i) / 11
				line.Reset().MoveTo(r.X+r.W*.22, r.Y+r.H*.99).
					CubeTo(r.X+r.W*.5, r.Y+r.H*(.56+t*.30), r.X+r.W*.77, r.Y+r.H*(1.16-t*.18), r.X+r.W, r.Y+r.H*(.32+t*.49))
				p.StrokePath(&line, .75, ui.RGBA(185, 229, 255, .2))
			}
		})
}
