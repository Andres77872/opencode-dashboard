package tui

import (
	"strings"

	lipgloss "charm.land/lipgloss/v2"
)

// Every tab renders into a fixed box (the panel interior). The helpers here
// keep that promise: views describe what they would like to show as blocks,
// and the layout drops or clips the least important ones so the frame never
// grows past the terminal and the footer never scrolls away.

// clipLine truncates one rendered line to width columns, ANSI-aware.
func clipLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(line) <= width {
		return line
	}
	return lipgloss.NewStyle().MaxWidth(width).Render(line)
}

// fitLines flattens embedded newlines, clips to height rows, and truncates
// every row to width columns. It is the last line of defence, not the layout:
// views budget their rows first and rely on this only for stray overflow.
func fitLines(lines []string, width, height int) []string {
	if height <= 0 {
		return nil
	}
	out := make([]string, 0, min(len(lines), height))
	for _, line := range lines {
		for _, part := range strings.Split(line, "\n") {
			if len(out) == height {
				return out
			}
			out = append(out, clipLine(part, width))
		}
	}
	return out
}

// oneLine collapses line breaks and tabs in user-provided text (titles,
// project names, error reasons) so a single value can never add rows.
func oneLine(s string) string {
	if !strings.ContainsAny(s, "\n\r\t") {
		return s
	}
	return strings.Join(strings.Fields(s), " ")
}

// wrapWords wraps text onto at most maxLines rows of width columns, breaking
// at spaces; the last row ends in "…" when the text still does not fit.
func wrapWords(text string, width, maxLines int) []string {
	if width <= 0 || maxLines <= 0 {
		return nil
	}
	var lines []string
	current := ""
	for _, word := range strings.Fields(text) {
		candidate := word
		if current != "" {
			candidate = current + " " + word
		}
		if lipgloss.Width(candidate) <= width {
			current = candidate
			continue
		}
		if len(lines) == maxLines-1 {
			return append(lines, truncateWithEllipsis(candidate, width))
		}
		if current != "" {
			lines = append(lines, current)
		}
		current = word
	}
	if current != "" {
		lines = append(lines, truncateWithEllipsis(current, width))
	}
	return lines
}

// block is one vertical section of a tab.
type block struct {
	lines []string
	// drop ranks how expendable the block is: 0 is required, and among the
	// rest the highest value goes first when the tab runs out of rows.
	drop int
	// min, when positive, lets the block shrink to that many rows before it
	// is dropped outright.
	min int
	// fit, when set, re-renders a shrinking block for the rows it was granted,
	// so it can lay itself out again instead of being cut off mid-section.
	fit func(rows int) []string
	// strip marks a one-line status row. Consecutive strips stack directly
	// under each other, without the blank row that separates other blocks.
	strip bool
}

// shrunk is the block's content at rows rows (fewer than it has).
func (b block) shrunk(rows int) []string {
	if b.fit != nil {
		if lines := b.fit(rows); len(lines) <= rows {
			return lines
		}
	}
	return b.lines[:rows]
}

// stackBlocks lays blocks out top to bottom with one blank row between them
// and returns at most height rows. When they do not fit, expendable blocks
// give way first, most expendable first: a shrinkable one shrinks to its
// minimum and is then dropped. Only after every expendable block is gone do
// required blocks shrink, the blank separators go, and the rest get clipped.
func stackBlocks(height int, blocks ...block) []string {
	live := make([]block, 0, len(blocks))
	for _, b := range blocks {
		if len(b.lines) > 0 {
			live = append(live, b)
		}
	}
	gapBefore := func(i int) bool {
		return i > 0 && !(live[i].strip && live[i-1].strip)
	}
	total := func() int {
		n := 0
		for i, b := range live {
			if gapBefore(i) {
				n++
			}
			n += len(b.lines)
		}
		return n
	}

	for excess := total() - height; excess > 0; excess = total() - height {
		idx := -1
		for i, b := range live {
			if b.drop > 0 && (idx < 0 || b.drop >= live[idx].drop) {
				idx = i
			}
		}
		if idx < 0 {
			break
		}
		if b := live[idx]; b.min > 0 && len(b.lines) > b.min {
			live[idx].lines = b.shrunk(max(len(b.lines)-excess, b.min))
			continue
		}
		live = append(live[:idx], live[idx+1:]...)
	}
	for i := len(live) - 1; i >= 0; i-- {
		excess := total() - height
		if excess <= 0 {
			break
		}
		if b := live[i]; b.min > 0 && len(b.lines) > b.min {
			live[i].lines = b.shrunk(max(len(b.lines)-excess, b.min))
		}
	}

	gaps := total() <= height
	out := make([]string, 0, max(height, 0))
	for i, b := range live {
		if gaps && gapBefore(i) {
			out = append(out, "")
		}
		out = append(out, b.lines...)
	}
	if len(out) > height {
		out = out[:max(height, 0)]
	}
	return out
}

// kpi is one headline number of a tab.
type kpi struct {
	label string
	value string
}

// renderKPIs renders a tab's headline numbers. With room it draws bordered
// cards (three rows); otherwise a single muted strip that costs one row.
func renderKPIs(s styles, width int, cards bool, items []kpi) []string {
	if len(items) == 0 {
		return nil
	}
	cardWidth := width / len(items)
	if cards && cardWidth >= 18 {
		rendered := make([]string, 0, len(items))
		for i, item := range items {
			w := cardWidth
			if i == len(items)-1 {
				w = width - cardWidth*(len(items)-1) // the last card takes the remainder
			}
			rendered = append(rendered, compactMetricCard(s, item.label, item.value, "", w))
		}
		return strings.Split(lipgloss.JoinHorizontal(lipgloss.Top, rendered...), "\n")
	}
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, s.MetricLabel.Render(item.label)+" "+s.MetricValue.Render(item.value))
	}
	// Tighten the separators first; then give up trailing numbers whole, so
	// the strip never ends in half a label.
	for n := len(parts); n > 1; n-- {
		for _, sep := range []string{"  ·  ", " · "} {
			if strip := strings.Join(parts[:n], s.Muted.Render(sep)); lipgloss.Width(strip) <= width {
				return []string{strip}
			}
		}
	}
	return []string{clipLine(parts[0], width)}
}

// tableColumn describes one column of a dense table.
type tableColumn[T any] struct {
	title string
	// width is the fixed cell width. Exactly one column per table leaves it at
	// zero and takes whatever is left (the name column).
	width int
	right bool // right-align the cell
	// from is the content width at which the column appears; zero means it is
	// essential and always shown.
	from int
	cell func(item T) string // rendered cell; may carry ANSI styling
}

const (
	tableRowPrefix = 2  // "> " cursor gutter
	tableFlexMin   = 14 // narrowest useful name column
)

// fitColumns picks the columns that fit in width and sizes the flexible one.
// Optional columns disappear first, widest threshold first, so the name column
// keeps a readable width.
func fitColumns[T any](cols []tableColumn[T], width int) []tableColumn[T] {
	active := make([]tableColumn[T], 0, len(cols))
	for _, c := range cols {
		if c.from <= width {
			active = append(active, c)
		}
	}
	flexWidth := func() int {
		fixed := tableRowPrefix + len(active) - 1
		for _, c := range active {
			fixed += c.width
		}
		return width - fixed
	}
	for flexWidth() < tableFlexMin {
		idx := -1
		for i, c := range active {
			if c.from > 0 && (idx < 0 || c.from >= active[idx].from) {
				idx = i
			}
		}
		if idx < 0 {
			break
		}
		active = append(active[:idx], active[idx+1:]...)
	}
	flex := max(flexWidth(), 4)
	for i := range active {
		if active[i].width == 0 {
			active[i].width = flex
		}
	}
	return active
}

func tableCell(text string, width int, right bool) string {
	if right {
		return padLeft(text, width)
	}
	return padRight(text, width)
}

func renderTableHeader[T any](s styles, cols []tableColumn[T]) string {
	cells := make([]string, 0, len(cols))
	for _, c := range cols {
		cells = append(cells, tableCell(c.title, c.width, c.right))
	}
	return s.TableHeader.Render(strings.Repeat(" ", tableRowPrefix) + strings.Join(cells, " "))
}

// renderTableRows renders up to limit rows windowed around the cursor.
func renderTableRows[T any](s styles, cols []tableColumn[T], items []T, cursor, limit int) []string {
	start, end := tableWindow(len(items), cursor, limit)
	rows := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		cells := make([]string, 0, len(cols))
		for _, c := range cols {
			cells = append(cells, tableCell(c.cell(items[i]), c.width, c.right))
		}
		line := strings.Join(cells, " ")
		if i == cursor {
			rows = append(rows, s.TableRowActive.Render("> "+line))
			continue
		}
		rows = append(rows, s.TableRow.Render("  "+line))
	}
	return rows
}

// tableWindow returns the [start, end) slice of total rows that keeps cursor
// visible within limit rows.
func tableWindow(total, cursor, limit int) (int, int) {
	if total <= 0 || limit <= 0 {
		return 0, 0
	}
	if total <= limit {
		return 0, total
	}
	start := clamp(cursor-(limit/2), 0, max(total-limit, 0))
	return start, min(start+limit, total)
}

// windowNote describes a windowed list, e.g. "rows 5-16 of 40".
func windowNote(total, cursor, limit int) string {
	start, end := tableWindow(total, cursor, limit)
	if total == 0 || (start == 0 && end == total) {
		return ""
	}
	return "rows " + formatInt(int64(start+1)) + "-" + formatInt(int64(end)) + " of " + formatInt(int64(total))
}
