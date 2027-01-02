package gateway

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/utsei/core/internal/pkg/ai"
	"github.com/utsei/core/internal/pkg/config"
	"github.com/utsei/core/internal/pkg/hub"
	"github.com/utsei/core/internal/pkg/memory"
	"github.com/utsei/core/modules/core/gateway/domain/service"
	"github.com/utsei/core/modules/core/gateway/handler"
)

type Module struct {
	rest   *handler.RESTHandler
	ws     *handler.WSHandler
	tts    http.Handler
	stt    http.Handler
	chat   http.Handler
	memory http.Handler
}

func NewModule() *Module {
	return &Module{}
}

func (m *Module) Name() string {
	return "gateway"
}

func (m *Module) Initialize(cfg config.Config, eventHub *hub.Hub) error {
	svc := service.NewGatewayService(eventHub)
	m.rest = handler.NewRESTHandler(svc)
	m.ws = handler.NewWSHandler(eventHub, svc, cfg.AllowedOrigins)
	m.tts = handler.NewTTSHandlerWithConfig(handler.TTSConfig{
		Provider:           cfg.TTSProvider,
		DisableAutoProsody: !cfg.TTSAutoProsody,
		ProsodyStrength:    cfg.TTSProsodyStrength,
		EdgeTTSBinary:      cfg.EdgeTTSBinary,
		EdgeTTSVoice:       cfg.EdgeTTSVoice,
		KokoroGRPCAddr:     cfg.KokoroGRPCAddr,
		KokoroBin:          cfg.KokoroBin,
		KokoroVoice:        cfg.KokoroVoice,
		KokoroLang:         cfg.KokoroLang,
		KokoroSpeed:        cfg.KokoroSpeed,
		KokoroModel:        cfg.KokoroModel,
		KokoroLib:          cfg.KokoroLib,
		KokoroVoiceDir:     cfg.KokoroVoiceDir,
		KokoroVocab:        cfg.KokoroVocab,
	})
	m.stt = handler.NewSTTHandlerWithConfig(handler.STTConfig{
		Provider:        cfg.STTProvider,
		SherpaServerURL: cfg.SherpaServerURL,
		Language:        cfg.SherpaLang,
	})

	var completer handler.AICompleter
	aiClient, err := ai.NewClientFromConfig(ai.ClientConfig{
		Endpoint:       cfg.AIEndpoint,
		WorkerKey:      cfg.AIWorkerKey,
		Model:          cfg.AIModel,
		TimeoutSeconds: cfg.AITimeoutSeconds,
	})
	if err != nil {
		if !errors.Is(err, ai.ErrNotConfigured) {
			return err
		}
		log.Printf("utsei/core: Cloudflare AI disabled (%v)", err)
	} else {
		completer = aiClient
	}

	var store *memory.Store
	if cfg.MemoryEnabled {
		store, err = memory.Open(cfg.MemoryFile)
		if err != nil {
			return fmt.Errorf("open local memory: %w", err)
		}
	}
	m.memory = handler.NewMemoryHandler(store)
	m.chat = handler.NewChatHandlerWithConfig(handler.ChatConfig{
		Completer:    completer,
		Memory:       store,
		SystemPrompt: cfg.AISystemPrompt,
		Timeout:      time.Duration(cfg.AITimeoutSeconds) * time.Second,
		Gateway:      svc,
	})
	return nil
}

func (m *Module) RegisterRoutes(mux *http.ServeMux, apiPrefix string) {
	m.rest.RegisterRoutes(mux, apiPrefix)
	m.ws.RegisterRoutes(mux)
	mux.Handle("POST "+apiPrefix+"/tts", m.tts)
	mux.Handle("POST "+apiPrefix+"/stt", m.stt)
	mux.Handle("POST "+apiPrefix+"/chat", m.chat)
	mux.Handle("POST "+apiPrefix+"/memory", m.memory)
}
