package opencode

import (
	"encoding/json"
	"strings"
	"testing"
)

// DeepSeek's gateway can leave its DSML markup in the content instead of the
// structured tool_calls field. The markup must never reach Flo's words, and
// the call it describes must still become one the runner can execute.
func TestExtractDSMLRecoversInvokeAndStripsMarkup(t *testing.T) {
	raw := "A tocar o álbum agora.\n" +
		`<｜DSML｜function_calls> <｜DSML｜invoke name="music.play"> ` +
		`<｜DSML｜parameter name="album_id" string="true">4ReYICbLpetFsgHPymqOlL</｜DSML｜parameter> ` +
		`</｜DSML｜invoke> </｜DSML｜function_calls>`

	text, calls := ExtractDSML(raw)
	if text != "A tocar o álbum agora." {
		t.Fatalf("text = %q; want the visible sentence only", text)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %+v; want one recovered invoke", calls)
	}
	call := calls[0]
	if call.Name != "music.play" {
		t.Fatalf("call name = %q; want music.play", call.Name)
	}
	if call.ID == "" || !strings.HasPrefix(call.ID, "call_dsml_") {
		t.Fatalf("call id = %q; want a synthetic call_dsml_ id", call.ID)
	}
	var args map[string]string
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		t.Fatalf("arguments %q: %v", call.Arguments, err)
	}
	if args["album_id"] != "4ReYICbLpetFsgHPymqOlL" {
		t.Fatalf("arguments = %v; want the string param", args)
	}
}

func TestExtractDSMLKeepsTypedParameters(t *testing.T) {
	raw := `<｜DSML｜invoke name="music.set_gain">` +
		`<｜DSML｜parameter name="delta" string="false">-0.1</｜DSML｜parameter>` +
		`<｜DSML｜parameter name="label" string="true">false</｜DSML｜parameter>` +
		`</｜DSML｜invoke>`

	text, calls := ExtractDSML(raw)
	if text != "" {
		t.Fatalf("text = %q; want empty", text)
	}
	if len(calls) != 1 {
		t.Fatalf("calls = %+v; want one call", calls)
	}
	var args map[string]any
	if err := json.Unmarshal([]byte(calls[0].Arguments), &args); err != nil {
		t.Fatalf("arguments %q: %v", calls[0].Arguments, err)
	}
	if args["delta"] != -0.1 {
		t.Fatalf("delta = %#v; want number -0.1", args["delta"])
	}
	if args["label"] != "false" {
		t.Fatalf("label = %#v; want the literal string false", args["label"])
	}
}

func TestExtractDSMLIsInertForOrdinaryText(t *testing.T) {
	raw := "  Sem marcação aqui.  "
	text, calls := ExtractDSML(raw)
	if text != raw || len(calls) != 0 {
		t.Fatalf("ExtractDSML(%q) = %q, %+v; want unchanged text", raw, text, calls)
	}
}

func TestExtractDSMLHandlesAsciiPipesAndStrayTags(t *testing.T) {
	raw := `olá <|DSML|invoke name="todo_list"><|DSML|parameter name="limit" string="false">3</|DSML|parameter></|DSML|invoke> fim`
	text, calls := ExtractDSML(raw)
	if text != "olá  fim" {
		t.Fatalf("text = %q; want the surrounding words", text)
	}
	if len(calls) != 1 || calls[0].Name != "todo_list" {
		t.Fatalf("calls = %+v; want todo_list", calls)
	}
}

func TestCompletionPrefersStructuredCallsAndStillCleansText(t *testing.T) {
	content := `feito <｜DSML｜invoke name="music.play"><｜DSML｜parameter name="query" string="true">x</｜DSML｜parameter></｜DSML｜invoke>`
	response := chatResponse{Model: "m"}
	response.Choices = append(response.Choices, struct {
		Message struct {
			Role      string  `json:"role"`
			Content   *string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	}{})
	response.Choices[0].Message.Content = &content

	completion := response.completion()
	if completion.Text != "feito" {
		t.Fatalf("text = %q; want the markup stripped", completion.Text)
	}
	if len(completion.Calls) != 1 {
		t.Fatalf("calls = %+v; want the recovered call when no structured call exists", completion.Calls)
	}
}
