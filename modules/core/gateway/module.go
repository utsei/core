package gateway

import (
	"net/http"

	"github.com/utsei/core/internal/pkg/config"
	"github.com/utsei/core/internal/pkg/hub"
	"github.com/utsei/core/modules/core/gateway/domain/service"
	"github.com/utsei/core/modules/core/gateway/handler"
)

type Module struct {
	rest *handler.RESTHandler
	ws   *handler.WSHandler
	tts  http.Handler
	stt  http.Handler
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
		Provider:         cfg.STTProvider,
		WhisperServerURL: cfg.WhisperServerURL,
		WhisperBin:       cfg.WhisperBin,
		WhisperModel:     cfg.WhisperModel,
		WhisperLang:      cfg.WhisperLang,
		WhisperPrompt:    cfg.WhisperPrompt,
	})
	return nil
}

func (m *Module) RegisterRoutes(mux *http.ServeMux, apiPrefix string) {
	m.rest.RegisterRoutes(mux, apiPrefix)
	m.ws.RegisterRoutes(mux)
	mux.Handle("POST "+apiPrefix+"/tts", m.tts)
	mux.Handle("POST "+apiPrefix+"/stt", m.stt)
}
