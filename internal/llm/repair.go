package llm

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// RepairJSON fixes the ways models commonly break the JSON of a tool
// call, and returns the repaired text when it is valid JSON afterwards:
// a code fence around it, text before or after the object, raw newlines
// and tabs inside strings, trailing commas, Python's True, False and None,
// and an object encoded a second time as a JSON string. JSON that was cut
// off is not completed: a write tool would get half a file.
func RepairJSON(s string) (string, bool) {
	t := strings.TrimSpace(s)
	if json.Valid([]byte(t)) {
		if inner, ok := unwrapString(t); ok {
			return inner, true
		}
		return t, t != s
	}
	t = stripFence(t)
	if i, j := strings.IndexByte(t, '{'), strings.LastIndexByte(t, '}'); i >= 0 && j > i {
		t = t[i : j+1]
	}
	t = repairText(t)
	if json.Valid([]byte(t)) {
		return t, true
	}
	return s, false
}

// unwrapString returns the object inside a JSON string that holds one.
func unwrapString(t string) (string, bool) {
	if !strings.HasPrefix(t, `"`) {
		return "", false
	}
	var inner string
	if json.Unmarshal([]byte(t), &inner) != nil {
		return "", false
	}
	inner = strings.TrimSpace(inner)
	if strings.HasPrefix(inner, "{") && json.Valid([]byte(inner)) {
		return inner, true
	}
	return "", false
}

var fenceRE = regexp.MustCompile("(?s)^```[a-zA-Z]*\\s*\\n?(.*?)\\n?```$")

func stripFence(t string) string {
	if m := fenceRE.FindStringSubmatch(t); m != nil {
		return strings.TrimSpace(m[1])
	}
	return t
}

// repairText walks the text once: inside strings it escapes control
// characters; outside it drops commas before a closing bracket and turns
// Python literals into JSON ones.
func repairText(t string) string {
	var b strings.Builder
	inString, escaped := false, false
	for i := 0; i < len(t); i++ {
		c := t[i]
		if inString {
			switch {
			case escaped:
				escaped = false
				b.WriteByte(c)
			case c == '\\':
				escaped = true
				b.WriteByte(c)
			case c == '"':
				inString = false
				b.WriteByte(c)
			case c == '\n':
				b.WriteString(`\n`)
			case c == '\r':
				b.WriteString(`\r`)
			case c == '\t':
				b.WriteString(`\t`)
			case c < 0x20:
				fmt.Fprintf(&b, `\u%04x`, c)
			default:
				b.WriteByte(c)
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			b.WriteByte(c)
		case c == ',':
			j := i + 1
			for j < len(t) && strings.IndexByte(" \t\r\n", t[j]) >= 0 {
				j++
			}
			if j < len(t) && (t[j] == '}' || t[j] == ']') {
				continue // trailing comma
			}
			b.WriteByte(c)
		default:
			replaced := false
			for word, lit := range map[string]string{"True": "true", "False": "false", "None": "null"} {
				if strings.HasPrefix(t[i:], word) && boundary(t, i-1) && boundary(t, i+len(word)) {
					b.WriteString(lit)
					i += len(word) - 1
					replaced = true
					break
				}
			}
			if !replaced {
				b.WriteByte(c)
			}
		}
	}
	return b.String()
}

// boundary reports whether position i is outside t or not part of a word.
func boundary(t string, i int) bool {
	if i < 0 || i >= len(t) {
		return true
	}
	c := t[i]
	return !(c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z')
}

// TextToolCall is a tool call a model wrote as text.
type TextToolCall struct {
	Name  string
	Input json.RawMessage
}

var textToolCallRE = regexp.MustCompile(`(?s)<tool_call>\s*(.*?)\s*</tool_call>`)

// TextToolCalls finds tool calls written as text in the <tool_call>
// format that open models use when the server does not parse them, and
// returns them with the text that remains. Calls of tools that do not
// exist are left in the text.
func TextToolCalls(text string, known func(string) bool) ([]TextToolCall, string) {
	var calls []TextToolCall
	rest := textToolCallRE.ReplaceAllStringFunc(text, func(block string) string {
		m := textToolCallRE.FindStringSubmatch(block)
		body, ok := RepairJSON(m[1])
		if !ok && !json.Valid([]byte(m[1])) {
			return block
		}
		if !ok {
			body = m[1]
		}
		var call struct {
			Name       string          `json:"name"`
			Arguments  json.RawMessage `json:"arguments"`
			Parameters json.RawMessage `json:"parameters"`
		}
		if json.Unmarshal([]byte(body), &call) != nil || call.Name == "" || !known(call.Name) {
			return block
		}
		args := call.Arguments
		if len(args) == 0 {
			args = call.Parameters
		}
		if len(args) == 0 || string(args) == "null" {
			args = json.RawMessage("{}")
		}
		if fixed, ok := RepairJSON(string(args)); ok {
			args = json.RawMessage(fixed)
		}
		calls = append(calls, TextToolCall{Name: call.Name, Input: args})
		return ""
	})
	return calls, strings.TrimSpace(rest)
}
