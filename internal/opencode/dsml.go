package opencode

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
)

// DeepSeek models served through OpenCode Go sometimes answer with literal
// DSML tool markup in the message content instead of the structured
// tool_calls field: their chat template emits tokens such as
// <｜DSML｜function_calls> when the gateway does not translate them. Left
// alone, the markup reaches the browser as Flo's words and the tool is never
// called. ExtractDSML recovers those calls and removes the markup from the
// visible text.

var (
	// dsmlTagRE matches one DSML tag, opening or closing, with the full-width
	// bars DeepSeek emits and the ASCII variant some gateways rewrite to.
	dsmlTagRE  = regexp.MustCompile(`(?s)<\s*(/)?\s*[｜|]\s*DSML\s*[｜|]\s*([^>]*)>`)
	dsmlAttrRE = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_]*)\s*=\s*"([^"]*)"`)
	// dsmlCallSeq gives synthetic call ids a process-wide sequence so a
	// conversation with several recovered turns never repeats a tool_call_id.
	dsmlCallSeq atomic.Uint64
)

type dsmlTag struct {
	start   int
	end     int
	closing bool
	keyword string
	attrs   map[string]string
}

type dsmlCall struct {
	name   string
	params map[string]any
}

type dsmlParam struct {
	name     string
	isString bool
	start    int
}

func parseDSMLTags(text string) []dsmlTag {
	matches := dsmlTagRE.FindAllStringSubmatchIndex(text, -1)
	tags := make([]dsmlTag, 0, len(matches))
	for _, m := range matches {
		body := strings.TrimSpace(text[m[4]:m[5]])
		keyword := body
		rest := ""
		if idx := strings.IndexAny(body, " \t\r\n"); idx >= 0 {
			keyword = body[:idx]
			rest = body[idx+1:]
		}
		tag := dsmlTag{
			start:   m[0],
			end:     m[1],
			closing: m[2] >= 0,
			keyword: strings.ToLower(strings.TrimSpace(keyword)),
		}
		if rest != "" {
			attrs := make(map[string]string)
			for _, attr := range dsmlAttrRE.FindAllStringSubmatch(rest, -1) {
				attrs[strings.ToLower(attr[1])] = attr[2]
			}
			tag.attrs = attrs
		}
		tags = append(tags, tag)
	}
	return tags
}

// ExtractDSML returns the visible text and any tool calls carried as literal
// DSML markup. Call ids are synthesised because the markup carries none.
func ExtractDSML(text string) (string, []ToolCall) {
	tags := parseDSMLTags(text)
	if len(tags) == 0 {
		return text, nil
	}
	var (
		visible strings.Builder
		calls   []ToolCall
		depth   int
		last    int
		active  *dsmlCall
		param   *dsmlParam
	)
	for _, tag := range tags {
		if depth == 0 {
			if tag.start > last {
				visible.WriteString(text[last:tag.start])
			}
			last = tag.end
			if tag.closing {
				// A stray closing tag has no block to drop: just hide it.
				continue
			}
			depth = 1
			switch tag.keyword {
			case "invoke":
				active = newDSMLCall(tag)
			case "parameter":
				param = newDSMLParam(tag)
			}
			continue
		}
		if !tag.closing {
			depth++
			switch tag.keyword {
			case "invoke":
				if active == nil {
					active = newDSMLCall(tag)
				}
			case "parameter":
				if active != nil && param == nil {
					param = newDSMLParam(tag)
				}
			}
			continue
		}
		switch {
		case param != nil && tag.keyword == "parameter":
			active.params[param.name] = dsmlParamValue(text[param.start:tag.start], param.isString)
			param = nil
		case active != nil && tag.keyword == "invoke":
			if call, ok := active.toolCall(); ok {
				calls = append(calls, call)
			}
			active = nil
		}
		depth--
		if depth == 0 {
			active = nil
			param = nil
			last = tag.end
		}
	}
	if depth == 0 && last < len(text) {
		visible.WriteString(text[last:])
	}
	return strings.TrimSpace(visible.String()), calls
}

func newDSMLCall(tag dsmlTag) *dsmlCall {
	return &dsmlCall{name: strings.TrimSpace(tag.attrs["name"]), params: map[string]any{}}
}

func newDSMLParam(tag dsmlTag) *dsmlParam {
	return &dsmlParam{
		name:     strings.TrimSpace(tag.attrs["name"]),
		isString: strings.EqualFold(strings.TrimSpace(tag.attrs["string"]), "true"),
		start:    tag.end,
	}
}

func (c *dsmlCall) toolCall() (ToolCall, bool) {
	if c == nil || c.name == "" {
		return ToolCall{}, false
	}
	arguments, err := json.Marshal(c.params)
	if err != nil {
		arguments = []byte("{}")
	}
	return ToolCall{
		ID:        fmt.Sprintf("call_dsml_%d", dsmlCallSeq.Add(1)),
		Name:      c.name,
		Arguments: string(arguments),
	}, true
}

// dsmlParamValue decodes a parameter body: string="true" keeps the exact text,
// otherwise the body is treated as JSON so numbers, booleans and arrays keep
// their type, with a plain string as the fallback.
func dsmlParamValue(raw string, isString bool) any {
	if isString {
		return raw
	}
	var decoded any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &decoded); err == nil {
		return decoded
	}
	return raw
}
