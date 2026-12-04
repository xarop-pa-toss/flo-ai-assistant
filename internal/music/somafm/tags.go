package somafm

import "strings"

// Tags and moods are hand-curated from each channel's live description and
// genre. They are the highest-weighted match signal, so keep them honest: a
// tag is a claim the description actually supports, not a wish.
//
// channelTags keys must cover every embedded channel; a channel added by a
// catalogue refresh without tags still matches on title/genre/description.
var channelTags = map[string]struct {
	Tags []string
	Mood string
}{
	"beatblender":    {[]string{"deep house", "downtempo", "chill", "night", "electronic"}, "deep house para a noite"},
	"brfm":           {[]string{"eclectic", "desert", "burning man", "rock", "experimental"}, "eclecticidade do deserto"},
	"bootliquor":     {[]string{"americana", "country", "roots", "folk", "western"}, "raízes americanas"},
	"bossa":          {[]string{"bossa nova", "samba", "brazilian", "world", "latin", "chill"}, "bossa suave"},
	"chillits":       {[]string{"chill", "downtempo", "camping", "live", "electronic"}, "chill ao ar livre"},
	"christmas":      {[]string{"christmas", "holiday", "lounge", "chill", "festive"}, "Natal em lounge"},
	"xmasrocks":      {[]string{"christmas", "holiday", "indie", "alternative", "rock"}, "Natal indie"},
	"cliqhop":        {[]string{"idm", "electronic", "experimental", "beats", "glitch"}, "IDM de bleeps"},
	"covers":         {[]string{"covers", "eclectic", "rock", "pop", "versions"}, "só versões"},
	"darkzone":       {[]string{"ambient", "dark", "atmospheric", "drone", "focus"}, "ambient sombrio"},
	"deepspaceone":   {[]string{"ambient", "space", "experimental", "electronic", "focus"}, "ambient espacial"},
	"defcon":         {[]string{"electronic", "hacking", "techno", "industrial", "specials"}, "música para hackers"},
	"deptstore":      {[]string{"christmas", "holiday", "lounge", "elevator", "vintage"}, "Natal de elevador"},
	"digitalis":      {[]string{"electronic", "alternative", "rock", "indie", "analog"}, "rock analógico digital"},
	"doomed":         {[]string{"ambient", "industrial", "dark", "gothic", "halloween"}, "industrial sombrio"},
	"dronezone":      {[]string{"ambient", "atmospheric", "focus", "sleep", "drone"}, "texturas atmosféricas"},
	"dz2":            {[]string{"ambient", "atmospheric", "experimental", "focus", "sleep"}, "ambient alternativo"},
	"dubstep":        {[]string{"dubstep", "dub", "bass", "electronic", "dance"}, "graves profundos"},
	"fluid":          {[]string{"hiphop", "instrumental", "soul", "trap", "electronic"}, "hip-hop instrumental"},
	"folkfwd":        {[]string{"folk", "indie", "alternative", "acoustic", "singer-songwriter"}, "folk indie"},
	"groovesalad":    {[]string{"ambient", "downtempo", "chill", "electronic", "focus"}, "ambient chilled"},
	"groovesalad2":   {[]string{"ambient", "downtempo", "chill", "electronic", "alternative"}, "ambient chilled alternativo"},
	"gsclassic":      {[]string{"ambient", "downtempo", "chill", "classic", "2000s"}, "clássicos do Groove Salad"},
	"reggae":         {[]string{"reggae", "ska", "rocksteady", "roots", "jamaican"}, "reggae clássico"},
	"illstreet":      {[]string{"lounge", "exotica", "bachelor pad", "vintage", "easy listening"}, "lounge vintage"},
	"insound":        {[]string{"oldies", "60s", "70s", "pop", "psychedelic", "euro"}, "pop europeu psicadélico"},
	"indiepop":       {[]string{"indie", "pop", "alternative", "rock", "guitar"}, "indie pop"},
	"jollysoul":      {[]string{"soul", "holiday", "christmas", "festive", "motown"}, "soul natalício"},
	"seventies":      {[]string{"70s", "rock", "album rock", "mellow", "classic"}, "rock dos anos 70"},
	"lush":           {[]string{"electronic", "vocals", "female", "mellow", "dream pop"}, "vozes etéreas"},
	"metal":          {[]string{"metal", "heavy", "doom", "thrash", "punk", "industrial"}, "metal em todas as formas"},
	"missioncontrol": {[]string{"ambient", "space", "electronic", "nasa", "focus"}, "ambient espacial"},
	"n5md":           {[]string{"ambient", "modern composition", "post-rock", "experimental", "instrumental"}, "composição moderna"},
	"poptron":        {[]string{"electropop", "indie", "dance", "alternative", "synth"}, "electropop"},
	"secretagent":    {[]string{"lounge", "spy", "soundtrack", "jazz", "easy listening"}, "lounge de espião"},
	"7soul":          {[]string{"soul", "oldies", "60s", "vinyl", "motown", "rhythm and blues"}, "soul em vinil"},
	"sf1033":         {[]string{"ambient", "news", "scanner", "san francisco", "experimental"}, "ambient com rádio polícia"},
	"sfinsf":         {[]string{"spoken", "readings", "science fiction", "authors", "talks"}, "leituras de ficção científica"},
	"scanner":        {[]string{"scanner", "news", "police", "live", "spoken"}, "scanner da polícia"},
	"live":           {[]string{"live", "specials", "events", "eclectic"}, "eventos ao vivo"},
	"specials":       {[]string{"specials", "jazz", "dub", "surf", "eclectic"}, "especiais rotativos"},
	"sonicuniverse":  {[]string{"soul", "jazz", "ambient", "eclectic", "instrumental"}, "jazz eclético"},
	"spacestation":   {[]string{"ambient", "electronic", "space", "downtempo", "focus"}, "electronica espacial"},
	"suburbsofgoa":   {[]string{"world", "asian", "desi", "beats", "electronic"}, "world beats asiáticos"},
	"synphaera":      {[]string{"ambient", "electronic", "space", "modern", "instrumental"}, "ambient espacial moderno"},
	"thistle":        {[]string{"celtic", "world", "folk", "traditional", "acoustic"}, "raízes celtas"},
	"tikitime":       {[]string{"tiki", "world", "vintage", "island", "exotica"}, "tiki vintage"},
	"thetrip":        {[]string{"house", "trance", "progressive", "electronic", "dance"}, "house progressivo"},
	"u80s":           {[]string{"80s", "synthpop", "new wave", "alternative", "electronic"}, "synthpop dos anos 80"},
	"vaporwaves":     {[]string{"vaporwave", "electronic", "retro", "chill", "ambient"}, "vaporwave"},
	"xmasinfrisko":   {[]string{"christmas", "holiday", "eclectic", "comedy", "festive"}, "Natal excêntrico"},
}

// Tags returns the curated tags for a channel id.
func Tags(channelID string) []string {
	entry, ok := channelTags[channelID]
	if !ok {
		return nil
	}
	out := make([]string, len(entry.Tags))
	copy(out, entry.Tags)
	return out
}

// Mood returns the curated one-line mood for a channel id.
func Mood(channelID string) string {
	return channelTags[channelID].Mood
}

// GenreLabel makes SomaFM's pipe-separated genre readable in speech.
func GenreLabel(genre string) string {
	parts := make([]string, 0, 3)
	for _, part := range splitPipe(genre) {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return joinComma(parts)
}

func splitPipe(s string) []string {
	out := make([]string, 0, 3)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '|' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}

func joinComma(parts []string) string {
	return strings.Join(parts, ", ")
}
