package tui

import lipgloss "charm.land/lipgloss/v2"

type styles struct {
	App            lipgloss.Style
	StatusBar      lipgloss.Style
	StatusTitle    lipgloss.Style
	StatusMeta     lipgloss.Style
	StatusAccent   lipgloss.Style
	BannerWarn     lipgloss.Style
	BannerError    lipgloss.Style
	TabRow         lipgloss.Style
	TabActive      lipgloss.Style
	TabInactive    lipgloss.Style
	TabStrip       lipgloss.Style // one-row tab bar for short or narrow terminals
	TabChipActive  lipgloss.Style
	TabChip        lipgloss.Style
	ContentArea    lipgloss.Style
	Panel          lipgloss.Style
	PanelTitle     lipgloss.Style
	Muted          lipgloss.Style
	Text           lipgloss.Style
	Accent         lipgloss.Style
	Success        lipgloss.Style
	Danger         lipgloss.Style
	Warn           lipgloss.Style
	Info           lipgloss.Style
	MetricCard     lipgloss.Style
	MetricLabel    lipgloss.Style
	MetricValue    lipgloss.Style
	TableHeader    lipgloss.Style
	TableRow       lipgloss.Style
	TableRowActive lipgloss.Style
	OverlayPanel   lipgloss.Style
	OverlayTitle   lipgloss.Style
	FilterPrompt   lipgloss.Style
	Footer         lipgloss.Style
	FooterKey      lipgloss.Style
	HelpPanel      lipgloss.Style
	EmptyState     lipgloss.Style
	// Cost-provenance semantics (mirrors the web markers).
	CostApprox  lipgloss.Style
	CostPartial lipgloss.Style
	CostUnknown lipgloss.Style
}

// Palette — deeper charcoal base with a warm amber accent. Every separation also
// carries a foreground/bold/border cue so the UI stays legible when a terminal
// downsamples the near-luminance bg0/bg1/bg2 trio to 16 colors.
const (
	bg0          = "#0E1013" // app base (deepest)
	bg1          = "#15181D" // content / panels
	bg2          = "#23262C" // chrome bands, active rows, header strip (neutral, no blue cast)
	line         = "#363A41" // borders / dividers (neutral gray — amber is reserved for accents)
	text         = "#E7EAF0"
	muted        = "#98A2B3"
	accent       = "#F59E0B" // amber — used sparingly for focus/accent only
	accentBright = "#FBBF24" // brighter amber for focal markers
	accentDim    = "#B7791F"
	green        = "#6EE7B7"
	red          = "#F87171"
	blue         = "#7DD3FC"
)

func newStyles() styles {
	// Text drawn inside a panel or on the status bar carries its band's
	// background itself. A terminal that ignores the colours View asks for would
	// otherwise show it on whatever background the user has.
	onPanel := lipgloss.NewStyle().Background(lipgloss.Color(bg1))
	onBar := lipgloss.NewStyle().Background(lipgloss.Color(bg2))
	return styles{
		App: lipgloss.NewStyle().
			Background(lipgloss.Color(bg0)).
			Foreground(lipgloss.Color(text)).
			Padding(0, 1),

		StatusBar: lipgloss.NewStyle().
			Background(lipgloss.Color(bg2)).
			Foreground(lipgloss.Color(text)).
			Padding(0, 1),

		StatusTitle: onBar.
			Foreground(lipgloss.Color(accentBright)).
			Bold(true),

		StatusMeta: onBar.Foreground(lipgloss.Color(muted)),

		StatusAccent: onBar.Foreground(lipgloss.Color(blue)),

		BannerWarn: lipgloss.NewStyle().
			Foreground(lipgloss.Color(bg0)).
			Background(lipgloss.Color(accent)).
			Bold(true).
			Padding(0, 1),

		BannerError: lipgloss.NewStyle().
			Foreground(lipgloss.Color(bg0)).
			Background(lipgloss.Color(red)).
			Bold(true).
			Padding(0, 1),

		TabRow: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)).
			Padding(0, 0, 1, 0),

		TabActive: lipgloss.NewStyle().
			Foreground(lipgloss.Color(bg0)).
			Background(lipgloss.Color(accent)).
			Bold(true).
			Border(lipgloss.Border{
				Top:    "─",
				Bottom: "━", // thicker bottom = clear active affordance
				Left:   "│",
				Right:  "│",
			}).
			BorderForeground(lipgloss.Color(accent)).
			BorderBackground(lipgloss.Color(accent)).
			Padding(0, 1),

		TabInactive: lipgloss.NewStyle().
			Foreground(lipgloss.Color(muted)).
			Background(lipgloss.Color(bg2)).
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color(line)).
			BorderBackground(lipgloss.Color(bg2)).
			Padding(0, 1),

		TabStrip: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)),

		// Chips carry the active cue in colour, weight and the bracket-free
		// label itself, so the strip stays readable in 16 colours.
		TabChipActive: lipgloss.NewStyle().
			Foreground(lipgloss.Color(bg0)).
			Background(lipgloss.Color(accent)).
			Bold(true),

		TabChip: lipgloss.NewStyle().
			Foreground(lipgloss.Color(muted)).
			Background(lipgloss.Color(bg1)),

		ContentArea: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)),

		Panel: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(line)).
			BorderBackground(lipgloss.Color(bg1)).
			Padding(0, 1),

		PanelTitle: onPanel.
			Foreground(lipgloss.Color(accent)).
			Bold(true),

		Muted: onPanel.Foreground(lipgloss.Color(muted)),
		Text:  onPanel.Foreground(lipgloss.Color(text)),
		Accent: onPanel.
			Foreground(lipgloss.Color(accent)).
			Bold(true),
		Success: onPanel.Foreground(lipgloss.Color(green)),
		Danger:  onPanel.Foreground(lipgloss.Color(red)),
		Warn:    onPanel.Foreground(lipgloss.Color(accent)),
		Info:    onPanel.Foreground(lipgloss.Color(blue)),

		MetricCard: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)).
			Border(lipgloss.NormalBorder()).
			BorderForeground(lipgloss.Color(line)).
			BorderBackground(lipgloss.Color(bg1)).
			Padding(0, 1),

		MetricLabel: onPanel.Foreground(lipgloss.Color(muted)),
		MetricValue: onPanel.Foreground(lipgloss.Color(text)).Bold(true),

		// Header strip: filled band + bold amber for strong column separation.
		TableHeader: lipgloss.NewStyle().
			Foreground(lipgloss.Color(accent)).
			Background(lipgloss.Color(bg2)).
			Bold(true),

		TableRow: lipgloss.NewStyle().Foreground(lipgloss.Color(text)),

		TableRowActive: lipgloss.NewStyle().
			Foreground(lipgloss.Color(text)).
			Background(lipgloss.Color(bg2)).
			Bold(true),

		OverlayPanel: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(accent)).
			BorderBackground(lipgloss.Color(bg1)).
			Padding(0, 1),

		OverlayTitle: lipgloss.NewStyle().
			Foreground(lipgloss.Color(bg0)).
			Background(lipgloss.Color(accent)).
			Bold(true).
			Padding(0, 1),

		FilterPrompt: lipgloss.NewStyle().
			Foreground(lipgloss.Color(text)).
			Background(lipgloss.Color(bg2)).
			Bold(true),

		Footer: lipgloss.NewStyle().
			Foreground(lipgloss.Color(muted)).
			Background(lipgloss.Color(bg2)).
			Padding(0, 1),

		FooterKey: lipgloss.NewStyle().
			Foreground(lipgloss.Color(accent)).
			Background(lipgloss.Color(bg2)).
			Bold(true),

		HelpPanel: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)).
			Border(lipgloss.DoubleBorder()).
			BorderForeground(lipgloss.Color(accent)).
			BorderBackground(lipgloss.Color(bg1)).
			Padding(1, 2),

		EmptyState: lipgloss.NewStyle().
			Background(lipgloss.Color(bg1)).
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(line)).
			BorderBackground(lipgloss.Color(bg1)).
			Foreground(lipgloss.Color(muted)).
			Padding(1, 2),

		CostApprox:  onPanel.Foreground(lipgloss.Color(accent)),
		CostPartial: onPanel.Foreground(lipgloss.Color(blue)),
		CostUnknown: onPanel.Foreground(lipgloss.Color(muted)),
	}
}
