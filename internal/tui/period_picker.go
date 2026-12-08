package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lipgloss "charm.land/lipgloss/v2"

	"opencode-dashboard/internal/stats"
)

type periodPickerMode int

const (
	periodPickerPresets periodPickerMode = iota
	periodPickerCustom
)

// periodPresets is the global set of quick ranges, ordered shortest → longest.
var periodPresets = stats.SupportedPeriodPresets()

var periodPresetLabels = map[string]string{
	"1h":  "Last hour",
	"6h":  "Last 6 hours",
	"12h": "Last 12 hours",
	"24h": "Last 24 hours",
	"72h": "Last 72 hours",
	"1d":  "Today (UTC)",
	"7d":  "Last 7 days",
	"14d": "Last 14 days",
	"30d": "Last 30 days",
	"1y":  "Last year",
	"all": "All time",
}

// periodPickerOverlayState drives the global time-range picker overlay.
type periodPickerOverlayState struct {
	visible     bool
	mode        periodPickerMode
	cursor      int // 0..len(periodPresets)-1 selects a preset; len selects "Custom range…"
	fromDraft   string
	toDraft     string
	customField int // 0 = from, 1 = to
	err         string
}

func indexOfPreset(period string) int {
	for i, p := range periodPresets {
		if p == period {
			return i
		}
	}
	return -1
}

// periodLabel renders the active period for the status bar / chrome.
func periodLabel(pq stats.PeriodQuery) string {
	if pq.From != "" {
		if pq.To == "" {
			return pq.From + " → now"
		}
		return pq.From + " → " + pq.To
	}
	if pq.Period == "" {
		return stats.DefaultPeriodPreset
	}
	return pq.Period
}

func (m *model) openPeriodPicker() {
	p := periodPickerOverlayState{visible: true}
	if m.period.From != "" {
		p.mode = periodPickerCustom
		p.fromDraft = m.period.From
		p.toDraft = m.period.To
		p.cursor = len(periodPresets)
	} else if idx := indexOfPreset(m.period.Period); idx >= 0 {
		p.cursor = idx
	} else {
		p.cursor = indexOfPreset(stats.DefaultPeriodPreset)
	}
	m.periodPicker = p
}

func (m *model) resetForPeriodChange() {
	m.dailyCursor = -1
	m.models.cursor = 0
	m.tools.cursor = 0
	m.projects.cursor = 0
	m.sessions.page = 1
	m.sessions.cursor = 0
}

func (m *model) applyPeriodPreset(preset string) (tea.Model, tea.Cmd) {
	m.period = stats.PeriodQuery{Period: preset}
	m.periodPicker = periodPickerOverlayState{}
	m.resetForPeriodChange()
	return m, m.reloadAll()
}

// validateCustomDates applies the explicit-range rule the HTTP API enforces
// (stats.ValidatePeriodRange — one rule, two front ends) and words the result
// for the picker.
func validateCustomDates(from, to string) (stats.PeriodQuery, string) {
	pq, issue := stats.ValidatePeriodRange(strings.TrimSpace(from), strings.TrimSpace(to), time.Now())
	switch issue {
	case stats.PeriodRangeValid:
		return pq, ""
	case stats.PeriodRangeFromMissing:
		return stats.PeriodQuery{}, "from date is required (YYYY-MM-DD)"
	case stats.PeriodRangeFromInvalid:
		return stats.PeriodQuery{}, "invalid from date: expected YYYY-MM-DD"
	case stats.PeriodRangeFromFuture:
		return stats.PeriodQuery{}, "from date cannot be in the future"
	case stats.PeriodRangeToInvalid:
		return stats.PeriodQuery{}, "invalid to date: expected YYYY-MM-DD"
	case stats.PeriodRangeToFuture:
		return stats.PeriodQuery{}, "to date cannot be in the future"
	default:
		return stats.PeriodQuery{}, "from must be before or equal to to"
	}
}

func (m *model) applyPeriodCustom() (tea.Model, tea.Cmd) {
	pq, errMsg := validateCustomDates(m.periodPicker.fromDraft, m.periodPicker.toDraft)
	if errMsg != "" {
		m.periodPicker.err = errMsg
		return m, nil
	}
	m.period = pq
	m.periodPicker = periodPickerOverlayState{}
	m.resetForPeriodChange()
	return m, m.reloadAll()
}

func (m *model) updatePeriodPickerKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	p := &m.periodPicker

	if p.mode == periodPickerPresets {
		switch {
		case matches(key, m.keys.Close...) || matches(key, m.keys.Period...):
			m.periodPicker = periodPickerOverlayState{}
			return m, nil
		case matches(key, m.keys.Up...):
			p.cursor = clamp(p.cursor-1, 0, len(periodPresets))
			return m, nil
		case matches(key, m.keys.Down...):
			p.cursor = clamp(p.cursor+1, 0, len(periodPresets))
			return m, nil
		case matches(key, m.keys.Top...):
			p.cursor = 0
			return m, nil
		case matches(key, m.keys.Bottom...):
			p.cursor = len(periodPresets)
			return m, nil
		case matches(key, m.keys.Select...):
			if p.cursor >= len(periodPresets) {
				p.mode = periodPickerCustom
				p.err = ""
				return m, nil
			}
			return m.applyPeriodPreset(periodPresets[p.cursor])
		}
		return m, nil
	}

	// Custom-range mode.
	switch {
	case matches(key, m.keys.Close...):
		p.mode = periodPickerPresets
		p.err = ""
		return m, nil
	case key == "tab" || key == "shift+tab":
		p.customField = (p.customField + 1) % 2
		return m, nil
	case key == "enter":
		return m.applyPeriodCustom()
	case key == "backspace" || key == "ctrl+h":
		if p.customField == 0 {
			p.fromDraft = trimTrailingRune(p.fromDraft)
		} else {
			p.toDraft = trimTrailingRune(p.toDraft)
		}
		return m, nil
	default:
		// Dates only: digits and dashes, at most YYYY-MM-DD long.
		draft := &p.fromDraft
		if p.customField == 1 {
			draft = &p.toDraft
		}
		for _, r := range msg.Text {
			if (r >= '0' && r <= '9' || r == '-') && len(*draft) < len("2006-01-02") {
				*draft += string(r)
			}
		}
		p.err = ""
		return m, nil
	}
}

func (m *model) renderPeriodPicker(bodyHeight int) string {
	s := m.styles
	p := m.periodPicker
	style := s.OverlayPanel
	lines := []string{s.PanelTitle.Render("Time range"), ""}

	if p.mode == periodPickerCustom {
		// The custom form replaces the preset list so it fits short terminals.
		lines = append(lines, s.Muted.Render("Custom range — dates as YYYY-MM-DD"), "")
		fromLine := "  from " + fieldValue(p.fromDraft)
		toLine := "  to   " + fieldValue(p.toDraft)
		if p.customField == 0 {
			fromLine = s.Accent.Render("> from ") + fieldValue(p.fromDraft) + s.Accent.Render("_")
		} else {
			toLine = s.Accent.Render("> to   ") + fieldValue(p.toDraft) + s.Accent.Render("_")
		}
		lines = append(lines, s.Text.Render(fromLine), s.Text.Render(toLine), s.Muted.Render("  leave \"to\" empty for \"until now\""))
		if p.err != "" {
			lines = append(lines, "", s.Danger.Render(p.err))
		}
		lines = append(lines, "", s.Muted.Render("Enter apply • Tab switch field • Esc back"))
		return m.placeOverlay(style, m.overlayWidth(52), lines, bodyHeight)
	}

	// Presets plus the "Custom range…" entry, windowed when the body is short.
	entries := len(periodPresets) + 1
	limit := max(bodyHeight-style.GetVerticalFrameSize()-4, 3)
	start, end := tableWindow(entries, p.cursor, limit)
	for i := start; i < end; i++ {
		row := "Custom range…"
		if i < len(periodPresets) {
			preset := periodPresets[i]
			row = padRight(periodPresetLabels[preset], 16) + s.Muted.Render("("+preset+")")
		}
		if i == p.cursor {
			lines = append(lines, s.TableRowActive.Render("> "+row))
		} else {
			lines = append(lines, s.TableRow.Render("  "+row))
		}
	}
	lines = append(lines, "", s.Muted.Render("Enter apply • j/k move • Esc cancel"))
	return m.placeOverlay(style, m.overlayWidth(52), lines, bodyHeight)
}

func fieldValue(v string) string {
	if v == "" {
		return lipgloss.NewStyle().Faint(true).Render("—")
	}
	return v
}
