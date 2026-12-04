package music

import (
	"context"
	"fmt"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/auth"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/lingo"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/adaptutil"
)

const (
	ToolUnfavourite = "music.unfavourite"
	ToolFavourites  = "music.favourites"
)

// FavouriteInput is the input for music.favourite and music.unfavourite.
type FavouriteInput struct {
	Source string `json:"source"`
}

// Favourite pins one configured stream to the signed-in member. It is a
// harmless write: no confirmation, no cross-user effect.
type Favourite struct {
	Store   *store.Store
	Sources []config.MusicSource
}

func (*Favourite) Name() string { return ToolFavourite }

func (t *Favourite) Run(ctx context.Context, in FavouriteInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	source, label, result := t.resolve(ctx, in.Source, lang)
	if result != nil {
		return *result, nil
	}
	if _, err := t.Store.AddMusicFavourite(ctx, actor.UserID, source); err != nil {
		return adaptutil.Internal(lang, ToolFavourite, "could not save the favourite"), nil
	}
	return adaptutil.Result(ToolFavourite,
		lingo.T(lang, "Guardei "+label+" nos teus favoritos.", "Saved "+label+" to your favourites."),
		map[string]any{"source": sourceRef{ID: source, Label: label}, "label": label, "favourite": true}), nil
}

func (t *Favourite) resolve(ctx context.Context, raw string, lang lingo.Lang) (string, string, *tools.ToolResult) {
	sourceID := strings.TrimSpace(raw)
	if sourceID == "" {
		result := adaptutil.Error(ToolFavourite, "bad_input", "source is required",
			lingo.T(lang, "Diz-me que estação queres guardar.", "Tell me which station to save."))
		return "", "", &result
	}
	if t.Store == nil {
		result := adaptutil.Internal(lang, ToolFavourite, "favourites are unavailable")
		return "", "", &result
	}
	for _, source := range t.Sources {
		if strings.EqualFold(source.ID, sourceID) {
			return source.ID, source.Label, nil
		}
	}
	result := adaptutil.Error(ToolFavourite, "bad_input", unknownSourceMessage(sourceID, t.Sources),
		lingo.T(lang, "Não tenho essa estação. "+sourceChoicesPT(t.Sources), "I don't have that station. "+sourceChoicesEN(t.Sources)))
	return "", "", &result
}

// Unfavourite removes a favourite. Removing something that was not there is a
// success, so a repeated voice command stays calm.
type Unfavourite struct {
	Store   *store.Store
	Sources []config.MusicSource
}

func (*Unfavourite) Name() string { return ToolUnfavourite }

func (t *Unfavourite) Run(ctx context.Context, in FavouriteInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	sourceID := strings.TrimSpace(in.Source)
	if sourceID == "" {
		return adaptutil.Error(ToolUnfavourite, "bad_input", "source is required",
			lingo.T(lang, "Diz-me que estação queres tirar dos favoritos.", "Tell me which station to remove from your favourites.")), nil
	}
	if t.Store == nil {
		return adaptutil.Internal(lang, ToolUnfavourite, "favourites are unavailable"), nil
	}
	label := sourceID
	for _, source := range t.Sources {
		if strings.EqualFold(source.ID, sourceID) {
			sourceID = source.ID
			label = source.Label
			break
		}
	}
	removed, err := t.Store.RemoveMusicFavourite(ctx, actor.UserID, sourceID)
	if err != nil {
		return adaptutil.Internal(lang, ToolUnfavourite, "could not remove the favourite"), nil
	}
	spoken := lingo.T(lang, "Tirei "+label+" dos teus favoritos.", "Removed "+label+" from your favourites.")
	if !removed {
		spoken = lingo.T(lang, label+" não estava nos teus favoritos.", label+" was not in your favourites.")
	}
	return adaptutil.Result(ToolUnfavourite, spoken,
		map[string]any{"source": sourceRef{ID: sourceID, Label: label}, "label": label, "favourite": false, "removed": removed}), nil
}

// FavouritesInput is empty; the member is taken from the session.
type FavouritesInput struct{}

// Favourites lists the signed-in member's saved stations.
type Favourites struct {
	Store   *store.Store
	Sources []config.MusicSource
}

func (*Favourites) Name() string { return ToolFavourites }

func (t *Favourites) Run(ctx context.Context, _ FavouritesInput, actor auth.AuthSession) (tools.ToolResult, error) {
	lang := lingo.FromContext(ctx)
	if t.Store == nil {
		return adaptutil.Internal(lang, ToolFavourites, "favourites are unavailable"), nil
	}
	saved, err := t.Store.ListMusicFavourites(ctx, actor.UserID)
	if err != nil {
		return adaptutil.Internal(lang, ToolFavourites, "could not read the favourites"), nil
	}
	type favouriteView struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}
	views := make([]favouriteView, 0, len(saved))
	labels := make([]string, 0, len(saved))
	for _, favourite := range saved {
		label := sourceLabel(t.Sources, favourite.SourceID)
		views = append(views, favouriteView{ID: favourite.SourceID, Label: label})
		labels = append(labels, label)
	}
	var spoken string
	switch len(views) {
	case 0:
		spoken = lingo.T(lang, "Ainda não tens favoritos.", "You have no favourites yet.")
	case 1:
		spoken = lingo.T(lang, "Tens um favorito: "+labels[0]+".", "You have one favourite: "+labels[0]+".")
	default:
		spoken = lingo.T(lang,
			fmt.Sprintf("Tens %d favoritos: %s.", len(views), joinNatural(labels, "e")),
			fmt.Sprintf("You have %d favourites: %s.", len(views), joinNatural(labels, "and")))
	}
	return adaptutil.Result(ToolFavourites, spoken, map[string]any{"favourites": views}), nil
}

func sourceLabel(sources []config.MusicSource, sourceID string) string {
	for _, source := range sources {
		if source.ID == sourceID {
			return source.Label
		}
	}
	return sourceID
}
