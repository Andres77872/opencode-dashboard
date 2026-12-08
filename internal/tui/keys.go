package tui

type keyMap struct {
	Quit        []string
	Help        []string
	Refresh     []string
	AutoRefresh []string // toggle the periodic refresh
	PrevTab     []string
	NextTab     []string
	Up          []string
	Down        []string
	Top         []string
	Bottom      []string
	PrevPage    []string
	NextPage    []string
	Metric      []string
	Select      []string // confirm in pickers; on a table row it only points at the web UI
	Filter      []string
	Sort        []string
	Period      []string // open the global time-range picker
	Source      []string // open the source picker
	Close       []string
}

func defaultKeyMap() keyMap {
	return keyMap{
		Quit:        []string{"q", "ctrl+c"},
		Help:        []string{"?"},
		Refresh:     []string{"r"},
		AutoRefresh: []string{"a"},
		PrevTab:     []string{"left", "h", "["},
		NextTab:     []string{"right", "l", "]"},
		Up:          []string{"up", "k"},
		Down:        []string{"down", "j"},
		Top:         []string{"g", "home"},
		Bottom:      []string{"G", "end"},
		PrevPage:    []string{"p", "pgup"},
		NextPage:    []string{"n", "pgdown"},
		Metric:      []string{"t"},
		Select:      []string{"enter", "space"},
		Filter:      []string{"/"},
		Sort:        []string{"s"},
		Period:      []string{"T"},
		Source:      []string{"S"},
		Close:       []string{"esc"},
	}
}

func matches(key string, options ...string) bool {
	for _, option := range options {
		if key == option {
			return true
		}
	}
	return false
}
