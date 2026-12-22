package soulbeet

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
)

func TestAcquirePromptCountsTheDownloads(t *testing.T) {
	cases := []struct {
		raw  string
		want string
	}{
		{`{"items":[{"artist":"A","title":"B"}]}`, "Queres que o Soulbeet descarregue 1 faixa?"},
		{`{"items":[{"artist":"A","title":"B"},{"artist":"C","title":"D"}]}`, "Queres que o Soulbeet descarregue 2 faixas?"},
		{`{"items":[{"kind":"album","artist":"A","title":"B","release_mbid":"r1"}]}`, "Queres que o Soulbeet descarregue o álbum «B»?"},
		{`{"items":[{"kind":"album","artist":"A","title":"B","release_mbid":"r1"},{"artist":"C","title":"D"}]}`, "Queres que o Soulbeet descarregue 1 álbum e 1 faixa?"},
		{`{}`, "Queres pedir música ao Soulbeet?"},
	}
	for _, tc := range cases {
		if got := acquirePrompt(context.Background(), json.RawMessage(tc.raw)); got != tc.want {
			t.Fatalf("prompt(%s) = %q; want %q", tc.raw, got, tc.want)
		}
	}
	en := lingo.WithLang(context.Background(), lingo.EN)
	if got := acquirePrompt(en, json.RawMessage(`{"items":[{"artist":"A","title":"B"},{"artist":"C","title":"D"}]}`)); got != "Should Soulbeet download 2 tracks?" {
		t.Fatalf("en prompt = %q; want the download count", got)
	}
	if got := acquirePrompt(en, json.RawMessage(`{"items":[{"kind":"album","artist":"A","title":"B","release_mbid":"r1"}]}`)); got != "Should Soulbeet download the album \"B\"?" {
		t.Fatalf("en album prompt = %q; want the album title", got)
	}
}
