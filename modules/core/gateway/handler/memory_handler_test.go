package handler

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/utsei/core/internal/pkg/ai"
	"github.com/utsei/core/internal/pkg/memory"
)

func TestMemoryAcrossChatSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "memory.json")
	openStore := func() *memory.Store {
		t.Helper()
		store, err := memory.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	fake := &fakeAICompleter{resp: &ai.Response{OutputText: "OK"}}
	call := func(h http.Handler, endpoint, body string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s returned %d: %s", endpoint, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	chat := NewChatHandlerWithConfig(ChatConfig{Completer: fake, Memory: openStore()})
	call(chat, "/chat", `{"message":"Namaku Rafi."}`)
	call(chat, "/chat", `{"message":"Warna favoritku biru."}`)

	store := openStore()
	chat = NewChatHandlerWithConfig(ChatConfig{Completer: fake, Memory: store})
	call(chat, "/chat", `{"message":"Berapa 2 tambah 2?"}`)
	if strings.Contains(fake.lastReq.Instructions, "Rafi") || strings.Contains(fake.lastReq.Instructions, "biru") {
		t.Fatal("unrelated chat received profile memory")
	}
	call(chat, "/chat", `{"message":"Siapa namaku?"}`)
	if !strings.Contains(fake.lastReq.Instructions, "Rafi") || strings.Contains(fake.lastReq.Instructions, "biru") {
		t.Fatal("name question should retrieve only the saved name")
	}
	call(chat, "/chat", `{"message":"Rekomendasi warna untuk kamar?"}`)
	if !strings.Contains(fake.lastReq.Instructions, "biru") || strings.Contains(fake.lastReq.Instructions, "Rafi") {
		t.Fatal("color question should retrieve only the saved color")
	}

	api := NewMemoryHandler(store)
	if body := call(api, "/memory", `{"action":"search","query":"warna"}`); !strings.Contains(body, "biru") {
		t.Fatalf("MCP search would miss voice memory: %s", body)
	}
	call(api, "/memory", `{"action":"remember","key":"favorite color","value":"purple"}`)
	call(chat, "/chat", `{"message":"What color should I choose?"}`)
	if !strings.Contains(fake.lastReq.Instructions, "purple") {
		t.Fatal("voice chat missed memory saved through the API")
	}
	call(api, "/memory", `{"action":"forget","key":"name"}`)
	if facts := openStore().Search("Siapa namaku?"); len(facts) > 0 {
		t.Fatalf("forgotten fact was still on disk: %v", facts)
	}
}
