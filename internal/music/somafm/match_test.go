package somafm

import (
	"reflect"
	"strings"
	"testing"
)

func TestMatchSoulJazzRanksSoulChannelsFirst(t *testing.T) {
	c := New(Config{Enabled: true})
	matches := c.Match("soul ou jazz", 6)
	if len(matches) < 2 {
		t.Fatalf("got %d matches, want at least 2", len(matches))
	}
	if matches[0].Channel.ID != "sonicuniverse" {
		t.Errorf("first = %s (%d), want sonicuniverse; all = %v", matches[0].Channel.ID, matches[0].Score, ids(matches))
	}
	if matches[1].Channel.ID != "7soul" {
		t.Errorf("second = %s (%d), want 7soul; all = %v", matches[1].Channel.ID, matches[1].Score, ids(matches))
	}
	// The curated tags are the strongest signal: Sonic Universe is tagged
	// both soul and jazz, Seven Inch Soul is tagged soul (and its title says
	// so), so neither can be beaten by a description-only hit.
	// Sonic Universe tags are "soul jazz ..." so the phrase bonus applies on
	// top of the two tag hits.
	if matches[0].Score != 2*weightTag+phraseBonus {
		t.Errorf("sonicuniverse score = %d, want %d", matches[0].Score, 2*weightTag+phraseBonus)
	}
	if matches[1].Score != weightTag {
		t.Errorf("7soul score = %d, want %d", matches[1].Score, weightTag)
	}
	for _, match := range matches {
		if match.Score < weightTag {
			t.Errorf("%s scored %d, below one curated tag", match.Channel.ID, match.Score)
		}
	}
}

func TestMatchDroneZonePrefersDroneZone(t *testing.T) {
	c := New(Config{Enabled: true})
	matches := c.Match("drone zone", 3)
	if len(matches) == 0 {
		t.Fatal("no matches for drone zone")
	}
	if matches[0].Channel.ID != "dronezone" {
		t.Errorf("first = %s, want dronezone", matches[0].Channel.ID)
	}
}

func TestMatchIsDeterministic(t *testing.T) {
	c := New(Config{Enabled: true})
	first := ids(c.Match("ambient", 10))
	for i := 0; i < 5; i++ {
		if got := ids(c.Match("ambient", 10)); !reflect.DeepEqual(got, first) {
			t.Fatalf("run %d = %v, want %v", i, got, first)
		}
	}
}

func TestMatchTieBreakIsScoreThenTitleThenID(t *testing.T) {
	channels := []Channel{
		{ID: "zzz", Title: "Night", Genre: "", Description: ""},
		{ID: "aaa", Title: "Night", Genre: "", Description: ""},
		{ID: "bbb", Title: "Night Drive", Genre: "", Description: ""},
	}
	c := New(Config{Enabled: true})
	c.setChannels(channels)
	c.mu.Lock()
	c.index = buildIndex(channels)
	c.mu.Unlock()
	matches := c.Match("night", 3)
	if want := []string{"aaa", "bbb", "zzz"}; !reflect.DeepEqual(ids(matches), want) {
		t.Fatalf("order = %v, want %v", ids(matches), want)
	}
}

func TestTokenizeFoldsAccentsAndDropsStopwords(t *testing.T) {
	got := tokenize("Põe música de Dragão Cósmico para mim, com Ação!")
	want := []string{"dragao", "cosmico", "mim", "acao"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokenize = %v, want %v", got, want)
	}
}

func TestFoldIsStable(t *testing.T) {
	if Fold("Dragão") != "dragao" || Fold("DRAGÃO") != "dragao" {
		t.Fatalf("fold did not normalise: %q %q", Fold("Dragão"), Fold("DRAGÃO"))
	}
}

func TestSynonymsReachCatalogueTags(t *testing.T) {
	c := New(Config{Enabled: true})
	if matches := c.Match("oitenta", 1); len(matches) == 0 || matches[0].Channel.ID != "u80s" {
		t.Fatalf("oitenta did not reach u80s: %v", ids(matches))
	}
	if matches := c.Match("relaxar", 3); len(matches) == 0 {
		t.Fatal("relaxar matched nothing")
	}
}

func TestMatchEmptyQuery(t *testing.T) {
	c := New(Config{Enabled: true})
	if matches := c.Match("quero ouvir música", 5); len(matches) != 0 {
		t.Fatalf("stopword-only query matched %v", ids(matches))
	}
}

func ids(matches []Match) []string {
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		out = append(out, match.Channel.ID)
	}
	return out
}

func TestTagsCoverEveryEmbeddedChannel(t *testing.T) {
	channels, err := parseChannels(snapshotJSON)
	if err != nil {
		t.Fatalf("parse snapshot: %v", err)
	}
	for _, channel := range channels {
		if len(Tags(channel.ID)) == 0 {
			t.Errorf("channel %s has no curated tags", channel.ID)
		}
		if strings.TrimSpace(Mood(channel.ID)) == "" {
			t.Errorf("channel %s has no mood", channel.ID)
		}
	}
}
