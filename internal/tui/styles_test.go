package tui

import (
	"testing"

	lipgloss "charm.land/lipgloss/v2"
)

// On a terminal with a light theme, text that brought its own near-white
// colour but no background was drawn on white and could not be read.
func TestTextStylesDoNotDependOnTheTerminalTheme(t *testing.T) {
	view := newTestModel(120, 36).View()
	if view.BackgroundColor == nil || view.ForegroundColor == nil {
		t.Error("the view must set the terminal's default colours, which unstyled cells use")
	}

	s := newStyles()
	for name, style := range map[string]lipgloss.Style{
		"StatusTitle": s.StatusTitle, "StatusMeta": s.StatusMeta, "StatusAccent": s.StatusAccent,
		"PanelTitle": s.PanelTitle, "Muted": s.Muted, "Text": s.Text, "Accent": s.Accent,
		"Success": s.Success, "Danger": s.Danger, "Warn": s.Warn, "Info": s.Info,
		"MetricLabel": s.MetricLabel, "MetricValue": s.MetricValue,
		"CostApprox": s.CostApprox, "CostPartial": s.CostPartial, "CostUnknown": s.CostUnknown,
	} {
		if _, unset := style.GetBackground().(lipgloss.NoColor); unset {
			t.Errorf("%s has a text colour but no background of its own", name)
		}
	}
}
