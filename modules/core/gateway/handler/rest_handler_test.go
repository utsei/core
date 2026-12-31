package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/utsei/core/internal/pkg/hub"
	"github.com/utsei/core/modules/core/gateway/domain/service"
	"github.com/utsei/core/modules/core/gateway/dto/response"
)

func TestSendMotionCommands(t *testing.T) {
	mux := http.NewServeMux()
	NewRESTHandler(service.NewGatewayService(hub.New())).RegisterRoutes(mux, "/api/v1")

	for _, tc := range []struct {
		name    string
		payload string
		code    int
	}{
		{"pose", `{"bones":{"RightUpperLeg":[-55,0,0]}}`, http.StatusAccepted},
		{"animation", `{"keyframes":[{"time":0},{"time":1,"rotation":[-360,0,0]}]}`, http.StatusAccepted},
		{"unknown", `{}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"type":"` + tc.name + `","payload":` + tc.payload + `}`
			recorder := httptest.NewRecorder()
			mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/api/v1/commands", strings.NewReader(body)))
			if recorder.Code != tc.code {
				t.Fatalf("status = %d, want %d: %s", recorder.Code, tc.code, recorder.Body)
			}
			if tc.code != http.StatusAccepted {
				return
			}
			var result response.CommandResponse
			if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if string(result.Event.Type) != tc.name || string(result.Event.Payload) != tc.payload {
				t.Fatalf("unexpected relayed event: %+v", result.Event)
			}
		})
	}
}
