package httpapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
)

type favouritesBody struct {
	Favourites []struct {
		Source string `json:"source"`
		Label  string `json:"label"`
	} `json:"favourites"`
}

// favouritesRequest sends a JSON-free request with a session cookie and device.
func favouritesRequest(env *authTestEnv, method, path string, cookie *http.Cookie, device string, body io.Reader) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, body)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if device != "" {
		req.Header.Set(httpapi.DeviceHeader, device)
	}
	env.router.ServeHTTP(rec, req)
	return rec
}

func TestMusicFavouritesAddListRemoveIdempotent(t *testing.T) {
	env := newMusicTestEnv(t)
	cookie, _ := env.login("u_wife", "7392", "wife-device", "dialogue")

	for i := 0; i < 2; i++ {
		rec := env.request(http.MethodPost, "/api/music/favourites", map[string]string{"source": "tsf"}, cookie, "wife-device")
		if rec.Code != http.StatusCreated {
			t.Fatalf("add #%d status = %d, want 201; body = %s", i+1, rec.Code, rec.Body.String())
		}
		var body struct {
			Source string `json:"source"`
			Label  string `json:"label"`
			Saved  bool   `json:"saved"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("decode add body: %v", err)
		}
		if body.Source != "tsf" || body.Label != "TSF" || !body.Saved {
			t.Fatalf("add body = %+v, want tsf/TSF/saved", body)
		}
	}

	list := favouritesRequest(env, http.MethodGet, "/api/music/favourites", cookie, "wife-device", nil)
	if list.Code != http.StatusOK {
		t.Fatalf("list status = %d, body = %s", list.Code, list.Body.String())
	}
	var favourites favouritesBody
	if err := json.Unmarshal(list.Body.Bytes(), &favourites); err != nil {
		t.Fatalf("decode list body: %v", err)
	}
	if len(favourites.Favourites) != 1 || favourites.Favourites[0].Source != "tsf" || favourites.Favourites[0].Label != "TSF" {
		t.Fatalf("favourites = %+v, want one tsf/TSF row", favourites.Favourites)
	}

	for i := 0; i < 2; i++ {
		rec := favouritesRequest(env, http.MethodDelete, "/api/music/favourites/tsf", cookie, "wife-device", nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("remove #%d status = %d, want 204; body = %s", i+1, rec.Code, rec.Body.String())
		}
	}
	list = favouritesRequest(env, http.MethodGet, "/api/music/favourites", cookie, "wife-device", nil)
	if err := json.Unmarshal(list.Body.Bytes(), &favourites); err != nil {
		t.Fatalf("decode empty list body: %v", err)
	}
	if len(favourites.Favourites) != 0 {
		t.Fatalf("favourites after remove = %+v, want none", favourites.Favourites)
	}
}

func TestMusicFavouriteUnknownSourceIs400(t *testing.T) {
	env := newMusicTestEnv(t)
	cookie, _ := env.login("u_wife", "7392", "wife-device", "dialogue")

	rec := env.request(http.MethodPost, "/api/music/favourites", map[string]string{"source": "nope"}, cookie, "wife-device")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "unknown_source" {
		t.Fatalf("code = %q, want unknown_source", code)
	}
}
