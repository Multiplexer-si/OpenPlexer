package main

import (
	"encoding/json"
	"io"

	"github.com/multiplexer-si/openplexer/internal/adapter/hook"
	"github.com/multiplexer-si/openplexer/internal/room"
)

// roomHookOutput is the advisory response for either supported agent. Callers
// select the resolved, enabled view and verify delivery for the installed agent.
func roomHookOutput(event string, verdict hook.Verdict, frame room.DisplayFrame) hook.Output {
	if verdict.Outcome != hook.Allow {
		return hook.Render(verdict)
	}
	if len(frame.Included) == 0 {
		return hook.Output{}
	}
	switch event {
	case "SessionStart", "UserPromptSubmit", "PreToolUse":
		var reply struct {
			HookSpecificOutput struct {
				HookEventName     string `json:"hookEventName"`
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		reply.HookSpecificOutput.HookEventName = event
		reply.HookSpecificOutput.AdditionalContext = frame.Text()
		text, _ := json.Marshal(reply)
		return hook.Output{Stdout: string(text) + "\n"}
	}
	return hook.Output{}
}

func writeRoomContext(out io.Writer, frame room.DisplayFrame, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(out).Encode(struct {
			LastSeq int64  `json:"last_seq"`
			Context string `json:"context"`
		}{frame.LastSeq(), frame.Text()})
	}
	_, err := io.WriteString(out, frame.Text())
	return err
}

type mcpTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func roomMCPContent(frame room.DisplayFrame) []mcpTextContent {
	return []mcpTextContent{{Type: "text", Text: frame.Text()}}
}
