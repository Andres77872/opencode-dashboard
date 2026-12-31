package main

import (
	"fmt"

	"github.com/dustin/go-humanize"

	usagecache "opencode-dashboard/internal/cache"
	"opencode-dashboard/internal/source"
)

// Keep one live entry per phase. Polls see the latest counts even on large
// imports, and the history keeps the earlier sources and any intervening
// notices (for example a queued pricing change).
func (c *cacheRuntime) updateJobProgress(label string, p usagecache.SyncProgress) {
	message := syncProgressMessage(label, p)
	c.mu.Lock()
	defer c.mu.Unlock()
	job := &c.job
	samePhase := job.lastLogProgress && job.Phase == p.Phase
	job.Phase = p.Phase
	job.ItemsDone = p.Done
	job.ItemsTotal = p.Total
	job.UpdatedAtMS = nowMilli()
	if samePhase {
		last := &job.Logs[len(job.Logs)-1]
		last.TimeMS, last.Message = job.UpdatedAtMS, message
		return
	}
	c.appendLogLocked("info", source.SourceID(p.SourceID), message)
	job.lastLogProgress = true
}

func syncProgressMessage(label string, p usagecache.SyncProgress) string {
	prefix := label + " · "
	switch p.Phase {
	case "plan":
		return prefix + "Preparing to read history"
	case "batches":
		read := "Read "
		if p.BytesRead > 0 {
			size := humanize.Bytes(p.BytesRead)
			if p.BytesRead >= humanize.GByte {
				size = fmt.Sprintf("%.2f GB", float64(p.BytesRead)/humanize.GByte)
			}
			if p.Done == 0 {
				return prefix + size + " read"
			}
			read = size + " read · "
		} else if p.Done == 0 {
			return prefix + "Reading history"
		}
		return prefix + read + syncCount(p.Messages, "message") + " · " + syncCount(p.Tools, "tool call")
	case "merge":
		return prefix + "Merging overlapping sessions"
	case "read":
		return prefix + "Reading new activity"
	case "sessions":
		return prefix + "Scanned " + syncCount(int(p.Done), "session")
	case "messages":
		return prefix + "Processed " + syncCount(int(p.Done), "message")
	case "write":
		if p.Done == 0 {
			return prefix + "Updating the index"
		}
		return prefix + "Processed " + syncCount(int(p.Done), "message") + " · " + syncCount(p.Requests, "model request")
	case "summaries":
		return prefix + "Updating session and hourly summaries"
	default:
		return prefix + "Syncing"
	}
}

func syncResultMessage(label string, report usagecache.SyncReport) string {
	if report.Messages == 0 && report.Tools == 0 {
		return label + " · No new activity to index"
	}
	action := "ready"
	if report.Mode == usagecache.SyncModeRebuild {
		action = "rebuilt"
	}
	return fmt.Sprintf("%s %s · %s · %s · %s", label, action,
		syncCount(report.Messages, "message"), syncCount(report.Requests, "model request"), syncCount(report.Tools, "tool call"))
}

func syncCount(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return humanize.Comma(int64(n)) + " " + noun
}
