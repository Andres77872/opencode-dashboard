package tui

import (
	"sort"
	"strings"

	"opencode-dashboard/internal/stats"
)

type modelSortMode string

const (
	modelSortCost     modelSortMode = "cost"
	modelSortMessages modelSortMode = "messages"
	modelSortSessions modelSortMode = "sessions"
	modelSortName     modelSortMode = "model"
)

type toolSortMode string

const (
	toolSortRuns     toolSortMode = "runs"
	toolSortErrors   toolSortMode = "errors"
	toolSortSuccess  toolSortMode = "ok"
	toolSortSessions toolSortMode = "sessions"
	toolSortName     toolSortMode = "tool"
)

type projectSortMode string

const (
	projectSortCost     projectSortMode = "cost"
	projectSortMessages projectSortMode = "messages"
	projectSortSessions projectSortMode = "sessions"
	projectSortName     projectSortMode = "project"
)

type filterState struct {
	cursor      int
	filter      string
	filterDraft string
}

type sessionTableState struct {
	page int
	// pageSize is the size the current page was requested with; it follows the
	// terminal height on every full reload.
	pageSize int
	filterState
	sort stats.SessionSortMode
}

type modelTableState struct {
	filterState
	sort modelSortMode
}

type toolTableState struct {
	filterState
	sort toolSortMode
}

type projectTableState struct {
	filterState
	sort projectSortMode
}

func (m *model) visibleModelEntries() []stats.ModelEntry {
	items := filterModels(m.data.Models.Models, m.models.filter)
	sortModelEntries(items, m.models.sort)
	return items
}

func (m *model) visibleToolEntries() []stats.ToolEntry {
	items := filterTools(m.data.Tools.Tools, m.tools.filter)
	sortToolEntries(items, m.tools.sort)
	return items
}

func (m *model) visibleProjectEntries() []stats.ProjectEntry {
	items := filterProjects(m.data.Projects.Projects, m.projects.filter)
	sortProjectEntries(items, m.projects.sort)
	return items
}

func filterModels(items []stats.ModelEntry, filter string) []stats.ModelEntry {
	needle := strings.ToLower(strings.TrimSpace(filter))
	filtered := make([]stats.ModelEntry, 0, len(items))
	for _, item := range items {
		if needle == "" || strings.Contains(strings.ToLower(item.ModelID), needle) || strings.Contains(strings.ToLower(item.ProviderID), needle) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func filterTools(items []stats.ToolEntry, filter string) []stats.ToolEntry {
	needle := strings.ToLower(strings.TrimSpace(filter))
	filtered := make([]stats.ToolEntry, 0, len(items))
	for _, item := range items {
		if needle == "" || strings.Contains(strings.ToLower(item.Name), needle) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func filterProjects(items []stats.ProjectEntry, filter string) []stats.ProjectEntry {
	needle := strings.ToLower(strings.TrimSpace(filter))
	filtered := make([]stats.ProjectEntry, 0, len(items))
	for _, item := range items {
		if needle == "" || strings.Contains(strings.ToLower(item.ProjectName), needle) || strings.Contains(strings.ToLower(item.ProjectID), needle) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func sortModelEntries(items []stats.ModelEntry, mode modelSortMode) {
	sort.Slice(items, func(i, j int) bool {
		switch mode {
		case modelSortMessages:
			if items[i].Messages != items[j].Messages {
				return items[i].Messages > items[j].Messages
			}
		case modelSortSessions:
			if items[i].Sessions != items[j].Sessions {
				return items[i].Sessions > items[j].Sessions
			}
		case modelSortName:
			if items[i].ModelID != items[j].ModelID {
				return items[i].ModelID < items[j].ModelID
			}
		default:
			if items[i].Cost != items[j].Cost {
				return items[i].Cost > items[j].Cost
			}
		}
		if items[i].Cost != items[j].Cost {
			return items[i].Cost > items[j].Cost
		}
		if items[i].Messages != items[j].Messages {
			return items[i].Messages > items[j].Messages
		}
		return items[i].ModelID < items[j].ModelID
	})
}

func sortToolEntries(items []stats.ToolEntry, mode toolSortMode) {
	sort.Slice(items, func(i, j int) bool {
		switch mode {
		case toolSortErrors:
			if items[i].Failures != items[j].Failures {
				return items[i].Failures > items[j].Failures
			}
		case toolSortSuccess:
			if items[i].Successes != items[j].Successes {
				return items[i].Successes > items[j].Successes
			}
		case toolSortSessions:
			if items[i].Sessions != items[j].Sessions {
				return items[i].Sessions > items[j].Sessions
			}
		case toolSortName:
			if items[i].Name != items[j].Name {
				return items[i].Name < items[j].Name
			}
		default:
			if items[i].Invocations != items[j].Invocations {
				return items[i].Invocations > items[j].Invocations
			}
		}
		if items[i].Invocations != items[j].Invocations {
			return items[i].Invocations > items[j].Invocations
		}
		return items[i].Name < items[j].Name
	})
}

func sortProjectEntries(items []stats.ProjectEntry, mode projectSortMode) {
	sort.Slice(items, func(i, j int) bool {
		switch mode {
		case projectSortMessages:
			if items[i].Messages != items[j].Messages {
				return items[i].Messages > items[j].Messages
			}
		case projectSortSessions:
			if items[i].Sessions != items[j].Sessions {
				return items[i].Sessions > items[j].Sessions
			}
		case projectSortName:
			if items[i].ProjectName != items[j].ProjectName {
				return items[i].ProjectName < items[j].ProjectName
			}
		default:
			if items[i].Cost != items[j].Cost {
				return items[i].Cost > items[j].Cost
			}
		}
		if items[i].Cost != items[j].Cost {
			return items[i].Cost > items[j].Cost
		}
		return items[i].ProjectName < items[j].ProjectName
	})
}

func nextModelSort(current modelSortMode) modelSortMode {
	switch current {
	case modelSortCost:
		return modelSortMessages
	case modelSortMessages:
		return modelSortSessions
	case modelSortSessions:
		return modelSortName
	default:
		return modelSortCost
	}
}

func nextToolSort(current toolSortMode) toolSortMode {
	switch current {
	case toolSortRuns:
		return toolSortErrors
	case toolSortErrors:
		return toolSortSuccess
	case toolSortSuccess:
		return toolSortSessions
	case toolSortSessions:
		return toolSortName
	default:
		return toolSortRuns
	}
}

func nextProjectSort(current projectSortMode) projectSortMode {
	switch current {
	case projectSortCost:
		return projectSortMessages
	case projectSortMessages:
		return projectSortSessions
	case projectSortSessions:
		return projectSortName
	default:
		return projectSortCost
	}
}

func renderModelSortLabel(mode modelSortMode) string {
	return string(mode)
}

func renderToolSortLabel(mode toolSortMode) string {
	return string(mode)
}

func renderProjectSortLabel(mode projectSortMode) string {
	return string(mode)
}

func nextSessionSort(current stats.SessionSortMode) stats.SessionSortMode {
	switch current {
	case stats.SessionSortNewest:
		return stats.SessionSortOldest
	case stats.SessionSortOldest:
		return stats.SessionSortCost
	case stats.SessionSortCost:
		return stats.SessionSortMessages
	default:
		return stats.SessionSortNewest
	}
}
