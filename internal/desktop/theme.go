package desktop

import (
	"runtime"

	"github.com/egoist/mygo/ui"
)

// Palette maps app-shell-ui semantic tokens to MyGo's native theme.
// There is no DOM; ui.Theme replaces CSS variables and data-theme.
type Palette struct {
	Theme    ui.Theme
	Sidebar  ui.Color
	Muted    ui.Color
	Selected ui.Color
}

func palette(dark bool) Palette {
	t := *ui.LightTheme()
	if dark {
		t = *ui.DarkTheme()
	}
	var sidebar, muted ui.Color
	if dark {
		t.Background, t.Surface = ui.Hex("#1C1C1E"), ui.Hex("#2C2C2E")
		t.Text, t.TextMuted = ui.Hex("#F5F5F7"), ui.Hex("#A1A1A6")
		t.Border = ui.RGBA(255, 255, 255, 0.08)
		sidebar, muted = ui.Hex("#161617"), ui.Hex("#3A3A3C")
		t = *t.WithAccent(ui.Hex("#0A84FF"))
	} else {
		t.Background, t.Surface = ui.Hex("#F4F5F7"), ui.Hex("#FFFFFF")
		t.Text, t.TextMuted = ui.Hex("#1C1C1E"), ui.Hex("#636366")
		t.Border = ui.RGBA(0, 0, 0, 0.08)
		sidebar, muted = ui.Hex("#EEF0F3"), ui.Hex("#F7F8FA")
		t = *t.WithAccent(ui.Hex("#007AFF"))
	}
	t.Radius, t.Spacing, t.FontSize = 8, 4, 14
	if runtime.GOOS == "windows" {
		// Use the installed Chinese UI family for both Latin and Han text,
		// avoiding mixed serif fallbacks in this primarily Chinese interface.
		t.Font = "Microsoft YaHei UI"
	}
	t.SurfaceHover, t.SurfacePressed = muted, muted
	amount := float32(0.12)
	if dark {
		amount = 0.22
	}
	return Palette{Theme: t, Sidebar: sidebar, Muted: muted, Selected: t.Surface.Mix(t.Accent, amount)}
}
