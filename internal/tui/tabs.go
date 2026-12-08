package tui

type tabID int

// Tabs follow the web dashboard's navigation order so both front ends read the
// same way. The constants index allTabs, so the two must stay in step.
const (
	tabOverview tabID = iota
	tabDaily
	tabProjects
	tabTools
	tabModels
	tabSessions
	tabQuotas
)

type tabDefinition struct {
	ID         tabID
	Index      int
	Label      string
	ShortLabel string
}

var allTabs = []tabDefinition{
	{ID: tabOverview, Index: 1, Label: "Overview", ShortLabel: "Over"},
	{ID: tabDaily, Index: 2, Label: "Daily", ShortLabel: "Daily"},
	{ID: tabProjects, Index: 3, Label: "Projects", ShortLabel: "Proj"},
	{ID: tabTools, Index: 4, Label: "Tools", ShortLabel: "Tools"},
	{ID: tabModels, Index: 5, Label: "Models", ShortLabel: "Models"},
	{ID: tabSessions, Index: 6, Label: "Sessions", ShortLabel: "Sess"},
	{ID: tabQuotas, Index: 7, Label: "Quotas", ShortLabel: "Quota"},
}

func nextTab(current tabID) tabID {
	idx := int(current) + 1
	if idx >= len(allTabs) {
		return allTabs[0].ID
	}
	return allTabs[idx].ID
}

func previousTab(current tabID) tabID {
	idx := int(current) - 1
	if idx < 0 {
		return allTabs[len(allTabs)-1].ID
	}
	return allTabs[idx].ID
}

func tabFromKey(key string) (tabID, bool) {
	for _, tab := range allTabs {
		if key == string(rune('0'+tab.Index)) {
			return tab.ID, true
		}
	}
	return tabOverview, false
}

func tabLabel(tab tabDefinition, short bool) string {
	if short {
		return tab.ShortLabel
	}
	return tab.Label
}

// tabIsTable reports whether a tab is a filterable/sortable table.
func tabIsTable(tab tabID) bool {
	switch tab {
	case tabProjects, tabTools, tabModels, tabSessions:
		return true
	default:
		return false
	}
}
