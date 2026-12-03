// Package adapters assembles the Phase 7 tool registry.
package adapters

import (
	"strings"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/store"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/calendar"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/images"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/maps"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/music"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/search"
	"github.com/xarop-pa-toss/flo-ai-assistant/internal/tools/adapters/todo"
)

const fallbackModel = "gemini-2.5-flash-lite"

// Config is the subset of server configuration the adapters need.
type Config struct {
	GeminiAPIKey string
	SearchModel  string
	ImageModel   string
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
	music.Register(r, st)

	searchModel := strings.TrimSpace(cfg.SearchModel)
	if searchModel == "" {
		searchModel = fallbackModel
	}
	imageModel := strings.TrimSpace(cfg.ImageModel)
	search.Register(r, search.New(cfg.GeminiAPIKey, searchModel))
	maps.Register(r, maps.New(cfg.GeminiAPIKey, searchModel))
	images.Register(r, images.New(cfg.GeminiAPIKey, imageModel))
}
