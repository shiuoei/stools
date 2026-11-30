package desktop

import "github.com/egoist/mygo/ui"

// One consistent stroke family; no external font or icon runtime.
func icon(paths string) *ui.SVG {
	return ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">` + paths + `</svg>`))
}

var (
	documentIcon   = icon(`<path d="M14 3H5v18h14V8zM14 3v5h5M8 12h8M8 16h6"/>`)
	networkIcon    = icon(`<rect x="8" y="3" width="8" height="6" rx="1"/><path d="M12 9v5M4 17v-3h16v3"/><rect x="1" y="17" width="6" height="4" rx="1"/><rect x="9" y="17" width="6" height="4" rx="1"/><rect x="17" y="17" width="6" height="4" rx="1"/>`)
	folderIcon     = icon(`<path d="M3 7V5h6l2 2h10v13H3z"/><path d="M3 11h18M8 15h8"/>`)
	captureIcon    = icon(`<rect x="3" y="6" width="18" height="14" rx="2"/><path d="M8 6l2-3h4l2 3"/><circle cx="12" cy="13" r="4"/>`)
	toolsIcon      = icon(`<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>`)
	settingsIcon   = icon(`<path d="M4 7h16M4 17h16"/><circle cx="9" cy="7" r="3"/><circle cx="15" cy="17" r="3"/>`)
	infoIcon       = icon(`<circle cx="12" cy="12" r="9"/><path d="M12 11v6M12 7h.01"/>`)
	starIcon       = icon(`<path d="M12 3l2.8 5.7 6.2.9-4.5 4.4 1.1 6.2-5.6-3-5.6 3 1.1-6.2L3 9.6l6.2-.9z"/>`)
	dataIcon       = icon(`<path d="M8 4H6a2 2 0 00-2 2v3a3 3 0 01-2 3 3 3 0 012 3v3a2 2 0 002 2h2M16 4h2a2 2 0 012 2v3a3 3 0 002 3 3 3 0 00-2 3v3a2 2 0 01-2 2h-2M11 10v.01M13 14v.01"/>`)
	arrowRightIcon = icon(`<path d="M5 12h14M14 7l5 5-5 5"/>`)
	clockIcon      = icon(`<circle cx="12" cy="12" r="9"/><path d="M12 7v5l3 2"/>`)
	clipboardIcon  = icon(`<path d="M9 5H5v16h14V5h-4"/><rect x="9" y="3" width="6" height="4" rx="1"/><path d="M8 12h8M8 16h5"/>`)
	editImageIcon  = icon(`<path d="M13 3H3v18h18V11M3 17l5-5 5 5M14 10l6-6 2 2-6 6-3 1z"/><circle cx="8" cy="7" r="1"/>`)
	themeIcon      = icon(`<circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M2 12h2M20 12h2M5 5l1.5 1.5M17.5 17.5L19 19M5 19l1.5-1.5M17.5 6.5L19 5"/>`)
)
