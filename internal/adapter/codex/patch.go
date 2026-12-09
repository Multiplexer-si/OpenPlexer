package codex

import (
	"strings"
	"unicode"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
)

const (
	beginMarker = "*** Begin Patch"
	endMarker   = "*** End Patch"
	environment = "*** Environment ID: "
	addFile     = "*** Add File: "
	deleteFile  = "*** Delete File: "
	updateFile  = "*** Update File: "
	moveTo      = "*** Move to: "
	endOfFile   = "*** End of File"
)

func isTrimmed(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x85, 0xa0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

func trim(s string) string { return strings.TrimFunc(s, isTrimmed) }

func linesOf(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimSuffix(line, "\r")
	}
	return lines
}

func framed(lines []string) bool {
	return len(lines) >= 2 && trim(lines[0]) == beginMarker && trim(lines[len(lines)-1]) == endMarker
}

func body(lines []string) ([]string, bool) {
	if framed(lines) {
		return lines[1 : len(lines)-1], true
	}
	if len(lines) < 4 {
		return nil, false
	}
	inner := lines[1 : len(lines)-1]
	switch lines[0] {
	case "<<EOF", "<<'EOF'", `<<"EOF"`:
		if strings.HasSuffix(lines[len(lines)-1], "EOF") && framed(inner) {
			return inner[1 : len(inner)-1], true
		}
	}
	return nil, false
}

func chunkLength(lines []string, at int, first bool) int {
	head := lines[at]
	start := -1
	switch {
	case head == "@@" || strings.HasPrefix(head, "@@ "):
		start = at + 1
	case first:
		start = at
	}
	if start < 0 || start >= len(lines) {
		return -1
	}
	n := 0
	for i := start; i < len(lines); i++ {
		line := lines[i]
		if line == endOfFile {
			if n == 0 {
				return -1
			}
			return start - at + n + 1
		}
		if line == "" || strings.ContainsRune(" +-", rune(line[0])) {
			n++
			continue
		}
		if n == 0 {
			return -1
		}
		break
	}
	return start - at + n
}

func updateEnd(lines []string, at int) int {
	i := at
	chunks := 0
	for i < len(lines) {
		if trim(lines[i]) == "" {
			i++
			continue
		}
		if strings.HasPrefix(lines[i], "***") {
			break
		}
		n := chunkLength(lines, i, chunks == 0)
		if n < 0 {
			return -1
		}
		i += n
		chunks++
	}
	if chunks == 0 {
		return -1
	}
	return i
}

// ParsePatch lists every path that the patch adds, updates, deletes, or moves
// to, in patch order, with no repeat. It returns false if Codex would not
// accept the text as a patch, or if a path is empty.
func ParsePatch(text string) ([]string, bool) {
	patch, ok := parsePatch(text)
	if !ok {
		return nil, false
	}
	var paths []string
	seen := map[string]bool{}
	for _, write := range patch.targets {
		if !seen[write.Path] {
			seen[write.Path] = true
			paths = append(paths, write.Path)
		}
	}
	return paths, true
}

type parsedPatch struct {
	targets             []hook.WriteTarget
	summary             []string
	explicitEnvironment bool
	ambiguousPath       bool
}

func (p *parsedPatch) add(raw string, kind hook.WriteKind) bool {
	path := trim(raw)
	if path == "" {
		return false
	}
	// The pre-tool parser trims the path. A post-tool claim must use the
	// same spelling Codex used, including any whitespace after the marker.
	if raw != path || strings.ContainsAny(raw, "\r\n") {
		p.ambiguousPath = true
	}
	p.targets = append(p.targets, hook.WriteTarget{Path: path, Kind: kind})
	return true
}

func parsePatch(text string) (parsedPatch, bool) {
	lines, ok := body(linesOf(trim(text)))
	if !ok {
		return parsedPatch{}, false
	}
	var patch parsedPatch
	i := 0
	if len(lines) > 0 && strings.HasPrefix(trim(lines[0]), environment) {
		patch.explicitEnvironment = true
		i++
	}
	if i >= len(lines) {
		return parsedPatch{}, false
	}
	for i < len(lines) {
		header := trim(lines[i])
		if header != strings.TrimSpace(lines[i]) {
			patch.ambiguousPath = true
		}
		switch {
		case strings.HasPrefix(header, addFile):
			path := header[len(addFile):]
			if !patch.add(path, hook.WriteThrough) {
				return parsedPatch{}, false
			}
			patch.summary = append(patch.summary, "A "+path)
			for i++; i < len(lines) && strings.HasPrefix(lines[i], "+"); i++ {
			}
		case strings.HasPrefix(header, deleteFile):
			path := header[len(deleteFile):]
			if !patch.add(path, hook.WriteEntry) {
				return parsedPatch{}, false
			}
			patch.summary = append(patch.summary, "D "+path)
			i++
		case strings.HasPrefix(header, updateFile):
			path := header[len(updateFile):]
			kind := hook.WriteThrough
			i++
			if i < len(lines) && strings.HasPrefix(lines[i], moveTo) {
				kind = hook.WriteEntry
			}
			if !patch.add(path, kind) {
				return parsedPatch{}, false
			}
			if kind == hook.WriteEntry {
				path = strings.TrimRightFunc(lines[i][len(moveTo):], unicode.IsSpace)
				if !patch.add(path, hook.WriteEntry) {
					return parsedPatch{}, false
				}
				i++
			}
			patch.summary = append(patch.summary, "M "+path)
			i = updateEnd(lines, i)
			if i < 0 {
				return parsedPatch{}, false
			}
		default:
			return parsedPatch{}, false
		}
	}
	return patch, true
}
