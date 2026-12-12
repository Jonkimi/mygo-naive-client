package app

import (
	"strings"

	s "github.com/egoist/mygo/style"

	"naive-client/internal/runner"
)

func filterLogEntries(entries []runner.LogEntry, levelFilter, sourceFilter, query string) []runner.LogEntry {
	levelFilter = strings.ToLower(strings.TrimSpace(levelFilter))
	sourceFilter = strings.ToLower(strings.TrimSpace(sourceFilter))
	queryLower := strings.ToLower(strings.TrimSpace(query))

	if levelFilter == "" && sourceFilter == "" && queryLower == "" {
		return entries
	}

	out := make([]runner.LogEntry, 0, len(entries))
	for _, entry := range entries {
		if sourceFilter != "" && detectLogLineSource(entry.Text) != sourceFilter {
			continue
		}
		if levelFilter != "" && detectLogLineLevel(entry.Text) != levelFilter {
			continue
		}
		if queryLower != "" && !strings.Contains(strings.ToLower(entry.Text), queryLower) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func joinLogEntries(entries []runner.LogEntry) string {
	lines := make([]string, len(entries))
	for i, e := range entries {
		lines[i] = e.Text
	}
	return strings.Join(lines, "\n")
}

func detectLogLineLevel(line string) string {
	upper := strings.ToUpper(line)
	if strings.Contains(upper, "[ERROR]") || strings.Contains(upper, "[FATAL]") || strings.Contains(upper, "ERROR:") || strings.Contains(line, "异常") || strings.Contains(line, "失败") {
		return "error"
	}
	if strings.Contains(upper, "[WARN]") || strings.Contains(upper, "[WARNING]") || strings.Contains(upper, "WARNING:") || strings.Contains(line, "警告") || strings.Contains(line, "回退") {
		return "warn"
	}
	if strings.Contains(upper, "[DEBUG]") || strings.Contains(upper, "[TRACE]") || strings.Contains(upper, "DEBUG:") {
		return "debug"
	}
	return "info"
}

func detectLogLineSource(line string) string {
	if strings.Contains(line, "[sing-box]") {
		return "gateway"
	}
	if strings.Contains(line, "[system]") {
		return "system"
	}
	return "other"
}

func filterLogLines(lines []string, levelFilter, sourceFilter, query string) []string {
	levelFilter = strings.ToLower(strings.TrimSpace(levelFilter))
	sourceFilter = strings.ToLower(strings.TrimSpace(sourceFilter))
	queryLower := strings.ToLower(strings.TrimSpace(query))

	if levelFilter == "" && sourceFilter == "" && queryLower == "" {
		return lines
	}

	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if sourceFilter != "" && detectLogLineSource(line) != sourceFilter {
			continue
		}
		if levelFilter != "" && detectLogLineLevel(line) != levelFilter {
			continue
		}
		if queryLower != "" && !strings.Contains(strings.ToLower(line), queryLower) {
			continue
		}
		out = append(out, line)
	}
	return out
}

func logLineColor(line string) s.Color {
	switch detectLogLineLevel(line) {
	case "error":
		return pal.redText
	case "warn":
		return pal.amberText
	case "debug":
		return pal.textDim
	default:
		return pal.text
	}
}
