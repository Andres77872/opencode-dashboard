package pi

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"opencode-dashboard/internal/config"
	"opencode-dashboard/internal/source"
)

type sessionFile struct {
	Path           string
	RealPath       string
	EncodedDirName string
	ModTime        time.Time
	Size           int64
}

type discoveryResult struct {
	sessionDir  string
	files       []sessionFile
	warnings    []string
	diagnostics source.SourceDiagnostics
	available   bool
}

func discoverData(ctx context.Context, piHome, explicitSessionDir string) discoveryResult {
	diag := source.SourceDiagnostics{Status: "ok"}
	if err := ctx.Err(); err != nil {
		diag.Status = "unavailable"
		diag.Reason = err.Error()
		return discoveryResult{diagnostics: diag}
	}

	homeInfo, homeErr := os.Stat(piHome)
	sessionSelection := config.ResolvePiSessionDir(piHome, explicitSessionDir)
	sessionDir := sessionSelection.Path

	var warnings []string
	if explicitSessionDir == "" && strings.TrimSpace(os.Getenv(config.EnvPiSessionDir)) == "" {
		if rel := config.ReadPiSettingsRelativeSessionDir(piHome); rel != "" {
			warnings = append(warnings, "Pi settings.json configures a relative sessionDir ("+rel+") that resolves per working directory; scanning default sessions directory instead")
		}
	}

	// If no custom session dir was explicitly provided and the agent dir itself
	// does not exist or is unreadable, report the agent dir failure clearly.
	usingDefaultSessions := sessionSelection.Source == "default Pi sessions"
	if usingDefaultSessions {
		if homeErr != nil {
			diag.Status = "unavailable"
			switch {
			case os.IsNotExist(homeErr):
				diag.Reason = "Pi agent directory not found: " + piHome
			case os.IsPermission(homeErr):
				diag.Reason = "Pi agent directory is not readable: " + piHome
			default:
				diag.Reason = "Pi agent directory cannot be accessed: " + homeErr.Error()
			}
			return discoveryResult{sessionDir: sessionDir, warnings: warnings, diagnostics: diag}
		}
		if !homeInfo.IsDir() {
			diag.Status = "unavailable"
			diag.Reason = "Pi agent path is not a directory: " + piHome
			return discoveryResult{sessionDir: sessionDir, warnings: warnings, diagnostics: diag}
		}
	}

	sessionInfo, sessErr := os.Stat(sessionDir)
	if sessErr != nil {
		if os.IsNotExist(sessErr) {
			if usingDefaultSessions {
				diag.Status = "empty"
				diag.Reason = "no Pi session transcripts found"
			} else {
				diag.Status = "unavailable"
				diag.Reason = "Pi sessions directory not found: " + sessionDir
			}
			return discoveryResult{sessionDir: sessionDir, warnings: warnings, diagnostics: diag}
		}
		diag.Status = "unavailable"
		if os.IsPermission(sessErr) {
			diag.Reason = "Pi sessions directory is not readable: " + sessionDir
		} else {
			diag.Reason = "Pi sessions directory cannot be accessed: " + sessErr.Error()
		}
		return discoveryResult{sessionDir: sessionDir, warnings: warnings, diagnostics: diag}
	}
	if !sessionInfo.IsDir() {
		diag.Status = "unavailable"
		diag.Reason = "Pi sessions path is not a directory: " + sessionDir
		return discoveryResult{sessionDir: sessionDir, warnings: warnings, diagnostics: diag}
	}

	files := discoverSessionFiles(ctx, sessionDir, &diag)
	if err := ctx.Err(); err != nil {
		diag.Status = "unavailable"
		diag.Reason = err.Error()
		return discoveryResult{sessionDir: sessionDir, warnings: warnings, diagnostics: diag}
	}
	diag.ScannedFiles = int64(len(files))
	if len(files) == 0 {
		diag.Status = "empty"
		diag.Reason = "no Pi session transcripts found"
		return discoveryResult{sessionDir: sessionDir, warnings: warnings, diagnostics: diag}
	}
	return discoveryResult{
		sessionDir:  sessionDir,
		files:       files,
		warnings:    warnings,
		diagnostics: diag,
		available:   true,
	}
}

// discoverSessionFiles enumerates Pi JSONL transcripts in both flat custom
// session directories (<root>/*.jsonl) and default grouped directories
// (<root>/--<encoded-cwd>--/*.jsonl), following non-cyclic directory symlinks.
func discoverSessionFiles(ctx context.Context, root string, diag *source.SourceDiagnostics) []sessionFile {
	entries, err := os.ReadDir(root)
	if err != nil {
		if !os.IsNotExist(err) {
			diag.Reason = appendReason(diag.Reason, "Pi sessions directory could not be read")
		}
		return nil
	}

	visitedDirs := make(map[string]bool)
	if realRoot, err := filepath.EvalSymlinks(root); err == nil {
		visitedDirs[filepath.Clean(realRoot)] = true
	} else {
		visitedDirs[filepath.Clean(root)] = true
	}

	seenFiles := make(map[string]bool)
	files := make([]sessionFile, 0)

	addJSONL := func(fullPath, encodedDir string, info os.FileInfo) {
		clean := filepath.Clean(fullPath)
		realPath := clean
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			realPath = filepath.Clean(resolved)
		}
		if seenFiles[realPath] {
			return
		}
		seenFiles[realPath] = true
		files = append(files, sessionFile{
			Path:           clean,
			RealPath:       realPath,
			EncodedDirName: encodedDir,
			ModTime:        info.ModTime().UTC(),
			Size:           info.Size(),
		})
	}

	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return files
		}
		name := entry.Name()
		lower := strings.ToLower(name)
		if lower == ".tmp" || lower == "tmp" || lower == "cache" {
			continue
		}
		fullPath := filepath.Join(root, name)
		statInfo, err := os.Stat(fullPath)
		if err != nil {
			if os.IsNotExist(err) || os.IsPermission(err) {
				continue
			}
			diag.Reason = appendReason(diag.Reason, "a Pi session entry could not be inspected")
			continue
		}
		if !statInfo.IsDir() {
			if strings.HasSuffix(lower, ".jsonl") {
				addJSONL(fullPath, "", statInfo)
			}
			continue
		}

		// Depth-1 subdirectory (e.g. --home-user-project-- or symlinked dir).
		realDir := filepath.Clean(fullPath)
		if resolved, err := filepath.EvalSymlinks(fullPath); err == nil {
			realDir = filepath.Clean(resolved)
		}
		if visitedDirs[realDir] {
			continue
		}
		visitedDirs[realDir] = true

		subEntries, err := os.ReadDir(fullPath)
		if err != nil {
			if !os.IsNotExist(err) {
				diag.Reason = appendReason(diag.Reason, "a Pi session project directory could not be read")
			}
			continue
		}
		for _, sub := range subEntries {
			if err := ctx.Err(); err != nil {
				return files
			}
			subName := sub.Name()
			if !strings.HasSuffix(strings.ToLower(subName), ".jsonl") {
				continue
			}
			subPath := filepath.Join(fullPath, subName)
			subInfo, err := os.Stat(subPath)
			if err != nil || subInfo.IsDir() {
				continue
			}
			addJSONL(subPath, name, subInfo)
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
	return files
}

func appendReason(current, next string) string {
	if next == "" {
		return current
	}
	if current == "" {
		return next
	}
	if strings.Contains(current, next) {
		return current
	}
	return current + "; " + next
}
