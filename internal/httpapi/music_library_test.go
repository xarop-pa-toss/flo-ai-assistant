package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/xarop-pa-toss/flo-ai-assistant/internal/httpapi"
	musiclib "github.com/xarop-pa-toss/flo-ai-assistant/internal/music"
)

type libraryTrack struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	Album     string `json:"album"`
	SizeBytes int64  `json:"sizeBytes"`
}

type libraryBody struct {
	Artists []struct {
		Name   string `json:"name"`
		Albums []struct {
			Name   string         `json:"name"`
			Tracks []libraryTrack `json:"tracks"`
		} `json:"albums"`
	} `json:"artists"`
	Total          int   `json:"total"`
	UploadMaxBytes int64 `json:"uploadMaxBytes"`
	CanManage      bool  `json:"canManage"`
}

type uploadBody struct {
	Track libraryTrack `json:"track"`
}

type favouritesBody struct {
	Favourites []struct {
		Source string `json:"source"`
		Label  string `json:"label"`
	} `json:"favourites"`
}

// libraryRequest sends a JSON-free request with a session cookie and device.
func libraryRequest(env *authTestEnv, method, path string, cookie *http.Cookie, device string, body io.Reader) *httptest.ResponseRecorder {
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

func uploadRequest(t *testing.T, env *authTestEnv, cookie *http.Cookie, device, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	return uploadRequestMeta(t, env, cookie, device, filename, "", "", data)
}

func uploadRequestMeta(t *testing.T, env *authTestEnv, cookie *http.Cookie, device, filename, artist, album string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("create form file: %v", err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatalf("write form file: %v", err)
	}
	if artist != "" {
		if err := writer.WriteField("artist", artist); err != nil {
			t.Fatalf("write artist field: %v", err)
		}
	}
	if album != "" {
		if err := writer.WriteField("album", album); err != nil {
			t.Fatalf("write album field: %v", err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/music/library", &buf)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.AddCookie(cookie)
	req.Header.Set(httpapi.DeviceHeader, device)
	env.router.ServeHTTP(rec, req)
	return rec
}

func guestCookie(t *testing.T, env *authTestEnv, device string) *http.Cookie {
	t.Helper()
	rec := env.request(http.MethodPost, "/api/auth/guest", map[string]string{
		"deviceId": device, "mode": "open",
	}, nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("guest login status = %d, body = %s", rec.Code, rec.Body.String())
	}
	return findCookie(t, rec, httpapi.SessionCookieName)
}

func TestMusicLibraryMemberListsWithoutManage(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_wife", "7392", "wife-device", "dialogue")

	rec := libraryRequest(env, http.MethodGet, "/api/music/library", cookie, "wife-device", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body libraryBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.CanManage {
		t.Fatal("canManage = true for a non-owner member")
	}
	if body.Total != 2 || len(body.Artists) != 1 || body.Artists[0].Name != musiclib.UnknownArtist {
		t.Fatalf("total/artists = %d/%+v, want 2 tracks under Sem artista", body.Total, body.Artists)
	}
	if len(body.Artists[0].Albums) != 1 || body.Artists[0].Albums[0].Name != musiclib.UnknownAlbum {
		t.Fatalf("albums = %+v, want one Sem álbum", body.Artists[0].Albums)
	}
	if body.UploadMaxBytes != 1<<20 {
		t.Fatalf("uploadMaxBytes = %d, want %d", body.UploadMaxBytes, 1<<20)
	}
	if strings.Contains(rec.Body.String(), env.cfg.MusicDir) {
		t.Fatalf("library body leaked the library path: %s", rec.Body.String())
	}
}

func TestMusicLibraryOwnerCanManage(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := libraryRequest(env, http.MethodGet, "/api/music/library", cookie, "owner-device", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	var body libraryBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if !body.CanManage {
		t.Fatal("canManage = false for the owner")
	}
}

func TestMusicLibraryGuestForbidden(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie := guestCookie(t, env, "guest-device")

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/music/library"},
		{http.MethodPost, "/api/music/library"},
		{http.MethodDelete, "/api/music/library/deadbeefdeadbeef"},
	} {
		rec := libraryRequest(env, tc.method, tc.path, cookie, "guest-device", nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s %s status = %d, want 403", tc.method, tc.path, rec.Code)
		}
		if code := decodeAPIError(t, rec).Error.Code; code != "guest_forbidden" {
			t.Fatalf("%s %s code = %q, want guest_forbidden", tc.method, tc.path, code)
		}
	}
}

func TestMusicLibraryMemberCannotUploadOrDelete(t *testing.T) {
	env, library := newMusicTestEnv(t)
	cookie, _ := env.login("u_wife", "7392", "wife-device", "dialogue")

	upload := uploadRequest(t, env, cookie, "wife-device", "song.mp3", []byte("abc"))
	if upload.Code != http.StatusForbidden {
		t.Fatalf("upload status = %d, want 403; body = %s", upload.Code, upload.Body.String())
	}
	track := library.Snapshot().Tracks()[0]
	del := libraryRequest(env, http.MethodDelete, "/api/music/library/"+track.ID, cookie, "wife-device", nil)
	if del.Code != http.StatusForbidden {
		t.Fatalf("delete status = %d, want 403; body = %s", del.Code, del.Body.String())
	}
	if code := decodeAPIError(t, del).Error.Code; code != "admin_forbidden" {
		t.Fatalf("delete code = %q, want admin_forbidden", code)
	}
}

func TestMusicLibraryOwnerUploadPlayAndDelete(t *testing.T) {
	env, library := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	data := []byte("audio-bytes")
	rec := uploadRequestMeta(t, env, cookie, "owner-device", "New Song.mp3", "New Artist", "New Album", data)
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status = %d, want 201; body = %s", rec.Code, rec.Body.String())
	}
	var body uploadBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode upload body: %v", err)
	}
	if body.Track.Title != "New Song" || body.Track.Artist != "New Artist" || body.Track.Album != "New Album" || body.Track.SizeBytes != int64(len(data)) {
		t.Fatalf("track = %+v, want New Song by New Artist on New Album with %d bytes", body.Track, len(data))
	}
	if _, ok := library.Snapshot().Resolve(body.Track.ID); !ok {
		t.Fatalf("uploaded track %q is not in the index", body.Track.ID)
	}

	url := trackPlayURL(t, env, body.Track.ID, "u_owner", "owner-device", time.Now().Add(musiclib.TrackTokenTTL))
	play := libraryRequest(env, http.MethodGet, url, cookie, "", nil)
	if play.Code != http.StatusOK {
		t.Fatalf("play status = %d, want 200; body = %s", play.Code, play.Body.String())
	}
	if got := play.Body.String(); got != string(data) {
		t.Fatalf("play body = %q, want %q", got, data)
	}

	del := libraryRequest(env, http.MethodDelete, "/api/music/library/"+body.Track.ID, cookie, "owner-device", nil)
	if del.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204; body = %s", del.Code, del.Body.String())
	}
	again := libraryRequest(env, http.MethodDelete, "/api/music/library/"+body.Track.ID, cookie, "owner-device", nil)
	if again.Code != http.StatusNotFound {
		t.Fatalf("second delete status = %d, want 404", again.Code)
	}
	if code := decodeAPIError(t, again).Error.Code; code != "not_found" {
		t.Fatalf("second delete code = %q, want not_found", code)
	}
}

func TestMusicLibraryUploadOversizedIs413(t *testing.T) {
	env, _ := newMusicTestEnvWithUploads(t, 1024)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := uploadRequest(t, env, cookie, "owner-device", "big.mp3", bytes.Repeat([]byte("x"), 1500))
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d, want 413; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "file_too_large" {
		t.Fatalf("code = %q, want file_too_large", code)
	}
}

func TestMusicLibraryUploadWrongExtensionIs400(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := uploadRequest(t, env, cookie, "owner-device", "notes.txt", []byte("hello"))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "unsupported_type" {
		t.Fatalf("code = %q, want unsupported_type", code)
	}
}

func TestMusicLibraryUploadDisabledIs503(t *testing.T) {
	env, _ := newMusicTestEnvWithUploads(t, 0)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	rec := uploadRequest(t, env, cookie, "owner-device", "song.mp3", []byte("abc"))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "uploads_disabled" {
		t.Fatalf("code = %q, want uploads_disabled", code)
	}
}

func TestMusicFavouritesAddListRemoveIdempotent(t *testing.T) {
	env, _ := newMusicTestEnv(t)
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

	list := libraryRequest(env, http.MethodGet, "/api/music/favourites", cookie, "wife-device", nil)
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
		rec := libraryRequest(env, http.MethodDelete, "/api/music/favourites/tsf", cookie, "wife-device", nil)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("remove #%d status = %d, want 204; body = %s", i+1, rec.Code, rec.Body.String())
		}
	}
	list = libraryRequest(env, http.MethodGet, "/api/music/favourites", cookie, "wife-device", nil)
	if err := json.Unmarshal(list.Body.Bytes(), &favourites); err != nil {
		t.Fatalf("decode empty list body: %v", err)
	}
	if len(favourites.Favourites) != 0 {
		t.Fatalf("favourites after remove = %+v, want none", favourites.Favourites)
	}
}

func TestMusicFavouriteUnknownSourceIs400(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_wife", "7392", "wife-device", "dialogue")

	rec := env.request(http.MethodPost, "/api/music/favourites", map[string]string{"source": "nope"}, cookie, "wife-device")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body = %s", rec.Code, rec.Body.String())
	}
	if code := decodeAPIError(t, rec).Error.Code; code != "unknown_source" {
		t.Fatalf("code = %q, want unknown_source", code)
	}
}

func TestMusicLibraryRejectsTraversalArtistAndAlbum(t *testing.T) {
	env, _ := newMusicTestEnv(t)
	cookie, _ := env.login("u_owner", "4821", "owner-device", "dialogue")

	for _, tc := range []struct{ artist, album string }{
		{"../../etc", "Album"},
		{"Artist", "a/b"},
		{"..", "Album"},
		{"Artist", `a\b`},
	} {
		rec := uploadRequestMeta(t, env, cookie, "owner-device", "song.mp3", tc.artist, tc.album, []byte("x"))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("upload(%q, %q) status = %d, want 400; body = %s", tc.artist, tc.album, rec.Code, rec.Body.String())
		}
		if code := decodeAPIError(t, rec).Error.Code; code != "invalid_upload" {
			t.Fatalf("upload(%q, %q) code = %q, want invalid_upload", tc.artist, tc.album, code)
		}
	}
}
