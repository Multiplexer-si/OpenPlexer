package hook

import (
	"errors"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/multiplexer-si/openplexer/internal/jsonedit"
)

const (
	postToolEvent   = "PostToolUse"
	sessionEndEvent = "SessionEnd"
	PostTool        = "post-tool"
	SessionEnd      = "session-end"
)

func eventStage(event string) string {
	switch event {
	case preToolUse:
		return PreTool
	case sessionStartEvent:
		return SessionStart
	case postToolEvent:
		return PostTool
	case sessionEndEvent:
		return SessionEnd
	}
	return ""
}

// ManagedCommand holds the literal arguments the installer recognizes.
type ManagedCommand struct {
	Executable string
	Home       string
	Portable   bool
}

func parseManaged(command, agent, stage string) (ManagedCommand, bool) {
	var words []string
	// Accept exactly the installer's shell quoting, including its spelling
	// for a quote in a literal. No shell evaluation is needed.
	for command = strings.Trim(command, " \t"); command != ""; command = strings.TrimLeft(command, " \t") {
		var value strings.Builder
		for command != "" && command[0] != ' ' && command[0] != '\t' {
			switch {
			case strings.HasPrefix(command, "'"):
				literal, rest, ok := strings.Cut(command[1:], "'")
				if !ok || strings.ContainsAny(literal, "\r\n\x00") {
					return ManagedCommand{}, false
				}
				value.WriteString(literal)
				command = rest
			case strings.HasPrefix(command, "\\'"):
				value.WriteByte('\'')
				command = command[2:]
			case plainWord.MatchString(command[:1]):
				value.WriteByte(command[0])
				command = command[1:]
			default:
				return ManagedCommand{}, false
			}
		}
		words = append(words, value.String())
	}
	if len(words) < 4 || (words[0] != "openplexer" && (!filepath.IsAbs(words[0]) || !isOpenplexer(words[0]))) {
		return ManagedCommand{}, false
	}
	parsed := ManagedCommand{Executable: words[0]}
	words = words[1:]
	switch {
	case len(words) > 1 && words[0] == "--home":
		parsed.Home, words = words[1], words[2:]
		if !filepath.IsAbs(parsed.Home) {
			return ManagedCommand{}, false
		}
	case strings.HasPrefix(words[0], "--home="):
		parsed.Home, words = strings.TrimPrefix(words[0], "--home="), words[1:]
		if !filepath.IsAbs(parsed.Home) {
			return ManagedCommand{}, false
		}
	}
	if len(words) == 4 && words[3] == "--project-home" {
		parsed.Portable, words = true, words[:3]
	}
	return parsed, len(words) == 3 && words[0] == "hook" && words[1] == agent && words[2] == stage
}

// StartupEntry records the location and meaning of a command in SessionStart.
type StartupEntry struct {
	File         string
	Group, Index int
	Command      ManagedCommand
	Recognized   bool
}

// StartupEntries reads each managed or unrecognized OpenPlexer startup entry.
func StartupEntries(file, agent string, text []byte) ([]StartupEntry, error) {
	if isBlank(text) {
		return nil, nil
	}
	l, err := inspect(text, agent, sessionStartEvent)
	if err != nil {
		return nil, err
	}
	if l.eventIdx < 0 {
		return nil, nil
	}
	var entries []StartupEntry
	for gi, group := range l.hooks.Members[l.eventIdx].Value.Elems {
		list, ok, _ := group.Get("hooks")
		if !ok || list.Kind != jsonedit.Array {
			continue
		}
		var matcher string
		if node, present, _ := group.Get("matcher"); present {
			if l.doc.Decode(node, &matcher) != nil {
				return nil, errors.New("invalid startup matcher")
			}
		}
		for hi, handler := range list.Elems {
			node, ok, _ := handler.Get("command")
			if !ok || node.Kind != jsonedit.String {
				continue
			}
			var command string
			if err := l.doc.Decode(node, &command); err != nil {
				return nil, errors.New("invalid startup command")
			}
			if !strings.Contains(command, "openplexer") {
				continue
			}
			parsed, managed := lifecycleCommand(l.doc, handler, command, agent, SessionStart)
			if managed && !canMatchStartup(matcher, agent) {
				continue
			}
			entries = append(entries, StartupEntry{File: file, Group: gi, Index: hi, Command: parsed, Recognized: managed})
		}
	}
	return entries, nil
}

func canMatchStartup(matcher, agent string) bool {
	if matcher == "" || matcher == "*" {
		return true
	}
	pattern, err := regexp.Compile(matcher)
	if err != nil {
		return true // An unknown matcher cannot disambiguate two entries.
	}
	if pattern.MatchString("startup") || pattern.MatchString("resume") {
		return true
	}
	return agent == "claude-code" && (pattern.MatchString("clear") || pattern.MatchString("compact"))
}

// UnrecognizedRoomHooks reports whether any Room lifecycle command names
// OpenPlexer but cannot be parsed as a managed entry.
func UnrecognizedRoomHooks(agent string, text []byte) bool {
	if isBlank(text) {
		return false
	}
	l, err := inspect(text, agent, sessionStartEvent)
	if err != nil {
		return false
	}
	for _, event := range l.hooks.Members {
		stage := eventStage(event.Key)
		if stage == "" || stage == PreTool || event.Value.Kind != jsonedit.Array {
			continue
		}
		for _, group := range event.Value.Elems {
			list, ok, _ := group.Get("hooks")
			if !ok || list.Kind != jsonedit.Array {
				continue
			}
			for _, handler := range list.Elems {
				node, ok, _ := handler.Get("command")
				var command string
				if !ok || l.doc.Decode(node, &command) != nil || !strings.Contains(command, "openplexer") {
					continue
				}
				_, managed := lifecycleCommand(l.doc, handler, command, agent, stage)
				if !managed {
					return true
				}
			}
		}
	}
	return false
}

func lifecycleCommand(doc *jsonedit.Doc, handler jsonedit.Node, command, agent, stage string) (ManagedCommand, bool) {
	parsed, ok := parseManaged(command, agent, stage)
	if _, args, _ := handler.Get("args"); args {
		return parsed, false
	}
	if kind, present, _ := handler.Get("type"); present {
		var name string
		ok = ok && doc.Decode(kind, &name) == nil && name == "command"
	}
	return parsed, ok
}

// ClaimHandlers returns the observer hooks for the agent's supported writes.
func (a Agent) ClaimHandlers(executable string) []Handler {
	prefix := shellQuote(executable) + " hook " + a.Name + " "
	var handlers []Handler
	if len(a.PostTools) != 0 {
		handlers = append(handlers, Handler{Agent: a.Name, Event: postToolEvent,
			Matcher: strings.Join(a.PostTools, "|"), Command: prefix + PostTool, Timeout: 2})
	}
	return append(handlers, Handler{Agent: a.Name, Event: sessionEndEvent, Command: prefix + SessionEnd, Timeout: 2})
}
