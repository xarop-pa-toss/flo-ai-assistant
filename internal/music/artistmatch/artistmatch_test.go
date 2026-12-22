package artistmatch

import "testing"

var libraryArtists = []string{
	"C-Mon & Kypski",
	"C-Mon",
	"Talking Heads",
	"Zé Roberto",
	"Nina Simone",
}

func TestCorrectRewritesASpokenTypo(t *testing.T) {
	cases := map[string]string{
		"C'Mon & Kipsky":  "C-Mon & Kypski",
		"cmon and kipsky": "C-Mon & Kypski",
		"C Mon Kipsky":    "C-Mon & Kypski",
	}
	for query, want := range cases {
		corrected, ok := Correct(query, libraryArtists)
		if !ok {
			t.Fatalf("Correct(%q) missed the artist", query)
		}
		if corrected != want {
			t.Fatalf("Correct(%q) = %q; want %q", query, corrected, want)
		}
	}
}

func TestCorrectKeepsWordsOutsideTheArtistName(t *testing.T) {
	corrected, ok := Correct("C'Mon & Kipsky Static Traveller", libraryArtists)
	if !ok {
		t.Fatal("Correct missed the artist in a title query")
	}
	if corrected != "C-Mon & Kypski Static Traveller" {
		t.Fatalf("corrected = %q; want the album title preserved", corrected)
	}
}

func TestCorrectFoldsAccents(t *testing.T) {
	corrected, ok := Correct("ze roberto", libraryArtists)
	if !ok || corrected != "Zé Roberto" {
		t.Fatalf("Correct(\"ze roberto\") = %q, %v; want Zé Roberto", corrected, ok)
	}
}

func TestCorrectPrefersTheFullArtistOverAPrefix(t *testing.T) {
	corrected, ok := Correct("C'Mon & Kipsky", libraryArtists)
	if !ok || corrected != "C-Mon & Kypski" {
		t.Fatalf("Correct = %q, %v; want the full artist rather than C-Mon", corrected, ok)
	}
}

func TestCorrectRefusesUnrelatedQueries(t *testing.T) {
	for _, query := range []string{"radiohead", "once in a lifetime", "a", "the"} {
		if corrected, ok := Correct(query, libraryArtists); ok {
			t.Fatalf("Correct(%q) = %q; want no match", query, corrected)
		}
	}
}
