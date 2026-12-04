package somafm

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestDisabledCatalogueAnswersNotFound proves FLO_MUSIC_SOMAFM_ENABLED=false
// turns every lookup into not-found and never reaches the network.
func TestDisabledCatalogueAnswersNotFound(t *testing.T) {
	fetches := 0
	c := New(Config{
		Enabled: false,
		SongsFetch: func(context.Context, string) ([]byte, error) {
			fetches++
			return nil, errors.New("must not be called")
		},
	})

	if c.Enabled() {
		t.Fatal("Enabled() = true for a disabled catalogue")
	}
	if _, ok := c.Channel("groovesalad"); ok {
		t.Fatal("Channel returned a channel while disabled")
	}
	if _, ok := c.Source("somafm-groovesalad"); ok {
		t.Fatal("Source returned a source while disabled")
	}
	if sources := c.Sources(); len(sources) != 0 {
		t.Fatalf("Sources() = %d entries, want 0", len(sources))
	}
	if matches := c.Match("soul jazz", 6); len(matches) != 0 {
		t.Fatalf("Match() = %v, want nil", matches)
	}
	if _, err := c.NowPlaying(context.Background(), "groovesalad"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("NowPlaying error = %v, want ErrDisabled", err)
	}
	if fetches != 0 {
		t.Fatalf("songs fetches = %d, want 0 while disabled", fetches)
	}
}

// TestMatchCapsQueryTokens proves the tokenizer cap: a query whose only useful
// word sits past the 32nd token must not score, so a pasted paragraph cannot
// drive per-channel set rebuilding.
func TestMatchCapsQueryTokens(t *testing.T) {
	c := New(Config{Enabled: true})

	fillers := make([]string, 0, maxQueryTokens)
	for i := 0; i < maxQueryTokens; i++ {
		fillers = append(fillers, "zz"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if matches := c.Match(strings.Join(append(fillers, "drone"), " "), 6); len(matches) != 0 {
		t.Fatalf("Match() = %v, want no matches once the useful token is past the cap", matches)
	}

	// The same word inside the cap still matches, so the cap is the only
	// reason the previous query scored nothing.
	if matches := c.Match(strings.Join(append([]string{"drone"}, fillers...), " "), 6); len(matches) == 0 {
		t.Fatal("Match() found nothing with the useful token inside the cap")
	}
}
