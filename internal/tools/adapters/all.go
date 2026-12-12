// Package adapters assembles the Phase 7 tool registry.
package adapters

import (
	"context"
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/config"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/navidrome"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/music/somafm"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/provider"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/calendar"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/images"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/maps"
	musicadapter "github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/search"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/soulbeet"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/todo"
)

const fallbackModel = "gemini-3.5-flash-lite"

// Config is the subset of server configuration the adapters need.
type Config struct {
	GeminiAPIKey string
	SearchModel  string
	ImageModel   string
	// MusicLibrary is the mutable local library index; nil yields an empty one.
	MusicLibrary     *music.Index
	MusicSources     []config.MusicSource
	MusicCatalogue   *somafm.Catalogue
	DefaultMusicGain float64
	// DataKey derives the signed token on local track playback URLs. It is the
	// deployment data key, never a separate secret.
	DataKey []byte
	// Soulbeet calls the household music server over MCP. Nil leaves the
	// Soulbeet tools unregistered.
	Soulbeet soulbeet.Caller
	// Navidrome streams the remote library and answers music.play searches
	// when no MCP grant is usable. Nil keeps playback local.
	Navidrome *navidrome.Client
	// FunctionModel resolves the operator's per-function model choice at call
	// time. Nil keeps the constructor models.
	FunctionModel func(ctx context.Context, function string) string
}

// NewRegistry builds the full registry with its own confirmation manager.
func NewRegistry(cfg Config, st *store.Store) *tools.Registry {
	r := tools.NewRegistry()
	registerAll(r, cfg, st)
	return r
}

// NewRegistryWithManager builds the full registry on an existing manager.
func NewRegistryWithManager(cfg Config, st *store.Store, manager *tools.Manager) *tools.Registry {
	r := tools.NewRegistry(tools.WithConfirmationManager(manager))
	registerAll(r, cfg, st)
	return r
}

func registerAll(r *tools.Registry, cfg Config, st *store.Store) {
	if r == nil {
		return
	}
	todo.Register(r, st)
	calendar.Register(r, st)
	musicadapter.Register(r, musicadapter.Config{
		Library:     cfg.MusicLibrary,
		Sources:     cfg.MusicSources,
		Catalogue:   cfg.MusicCatalogue,
		DefaultGain: cfg.DefaultMusicGain,
		Store:       st,
		DataKey:     cfg.DataKey,
		Remote:      cfg.Navidrome,
	})

	searchModel := strings.TrimSpace(cfg.SearchModel)
	if searchModel == "" {
		searchModel = fallbackModel
	}
	imageModel := strings.TrimSpace(cfg.ImageModel)
	searchTool := search.New(cfg.GeminiAPIKey, searchModel)
	mapsTool := maps.New(cfg.GeminiAPIKey, searchModel)
	imageTool := images.New(cfg.GeminiAPIKey, imageModel)
	if cfg.FunctionModel != nil {
		modelAt := func(function string) func(context.Context) string {
			return func(ctx context.Context) string { return cfg.FunctionModel(ctx, function) }
		}
		searchTool.WithModelFunc(modelAt(provider.FunctionSearch))
		mapsTool.WithModelFunc(modelAt(provider.FunctionSearch))
		imageTool.WithModelFunc(modelAt(provider.FunctionImage))
	}
	search.Register(r, searchTool)
	maps.Register(r, mapsTool)
	images.Register(r, imageTool)
	soulbeet.Register(r, cfg.Soulbeet)
}
