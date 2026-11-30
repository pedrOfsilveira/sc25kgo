package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedrOfsilveira/sc25kgo/internal/store"
)

func newTestServer(t *testing.T, password string) *httptest.Server {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	static := fstest.MapFS{"index.html": {Data: []byte("<h1>SC25K</h1>")}}
	h := New(st, Options{
		Password: password,
		Static:   static,
		PhotoDir: filepath.Join(t.TempDir(), "photos"),
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

// call performs a request and decodes a JSON response into out (if non-nil).
func call(t *testing.T, srv *httptest.Server, method, path, body string, out any) int {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		if err := json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatalf("%s %s: decode: %v", method, path, err)
		}
	}
	return res.StatusCode
}

func TestHealthz(t *testing.T) {
	srv := newTestServer(t, "")
	var body map[string]string
	if code := call(t, srv, "GET", "/healthz", "", &body); code != 200 || body["status"] != "ok" {
		t.Fatalf("healthz = %d %v", code, body)
	}
}

func TestStages(t *testing.T) {
	srv := newTestServer(t, "")

	var stages []store.StageSummary
	if code := call(t, srv, "GET", "/api/stages", "", &stages); code != 200 || len(stages) != 27 {
		t.Fatalf("list stages = %d, %d items", code, len(stages))
	}

	var stage store.Stage
	if code := call(t, srv, "GET", "/api/stages/27", "", &stage); code != 200 || stage.Week != 9 || len(stage.Intervals) != 3 {
		t.Fatalf("get stage = %d %+v", code, stage)
	}

	var e map[string]string
	if code := call(t, srv, "GET", "/api/stages/abc", "", &e); code != 400 {
		t.Errorf("bad id = %d", code)
	}
	if code := call(t, srv, "GET", "/api/stages/99", "", &e); code != 404 {
		t.Errorf("missing stage = %d", code)
	}
	if code := call(t, srv, "GET", "/api/nope", "", &e); code != 404 || e["error"] == "" {
		t.Errorf("unknown endpoint = %d %v", code, e)
	}
}

func TestRunLifecycle(t *testing.T) {
	srv := newTestServer(t, "")

	var created struct {
		Run       store.RunRecord `json:"run"`
		Profile   store.Profile   `json:"profile"`
		NewBadges []string        `json:"newBadges"`
	}
	code := call(t, srv, "POST", "/api/runs",
		`{"stageId":1,"status":"completed","elapsedSeconds":1805}`, &created)
	if code != 201 || created.Run.XPEarned != 115 || created.Profile.XP != 115 {
		t.Fatalf("create run = %d %+v", code, created)
	}
	if len(created.NewBadges) != 1 || created.NewBadges[0] != "first-run" {
		t.Errorf("newBadges = %v, want [first-run]", created.NewBadges)
	}

	var badges []store.Badge
	if code := call(t, srv, "GET", "/api/badges", "", &badges); code != 200 || len(badges) == 0 || !badges[0].Unlocked {
		t.Fatalf("badges = %d %+v", code, badges)
	}

	var runs []store.RunRecord
	if code := call(t, srv, "GET", "/api/runs", "", &runs); code != 200 || len(runs) != 1 {
		t.Fatalf("list runs = %d %d", code, len(runs))
	}

	var p store.Progress
	if code := call(t, srv, "GET", "/api/progress", "", &p); code != 200 ||
		p.CompletedCount != 1 || p.NextStage == nil || p.NextStage.ID != 2 {
		t.Fatalf("progress = %d %+v", code, p)
	}
}

func TestCreateRunValidation(t *testing.T) {
	srv := newTestServer(t, "")
	cases := map[string]int{
		`{"stageId":1,"status":"won"}`:                            400,
		`{"stageId":1,"status":"completed","x":1}`:                400, // unknown field
		`{"stageId":1,"status":"completed"} {}`:                   400, // two objects
		`not json`:                                                400,
		`{"stageId":99,"status":"completed"}`:                     404,
		`{"stageId":1,"status":"canceled","completedSeconds":-1}`: 400,
	}
	for body, want := range cases {
		var e map[string]string
		if code := call(t, srv, "POST", "/api/runs", body, &e); code != want || e["error"] == "" {
			t.Errorf("POST %s = %d %v, want %d", body, code, e, want)
		}
	}
}

func TestProfile(t *testing.T) {
	srv := newTestServer(t, "")
	var p store.Profile
	if code := call(t, srv, "PATCH", "/api/profile", `{"name":"pedro","vibrationEnabled":false}`, &p); code != 200 ||
		p.Name != "PEDRO" || p.VibrationEnabled || !p.SoundEnabled {
		t.Fatalf("patch profile = %d %+v", code, p)
	}
	var e map[string]string
	if code := call(t, srv, "PATCH", "/api/profile", `{"name":""}`, &e); code != 400 {
		t.Errorf("empty name = %d", code)
	}
}

func TestBasicAuth(t *testing.T) {
	srv := newTestServer(t, "s3cret")

	var e map[string]string
	if code := call(t, srv, "GET", "/api/progress", "", &e); code != 401 {
		t.Errorf("no credentials = %d, want 401", code)
	}
	if code := call(t, srv, "GET", "/healthz", "", &e); code != 200 {
		t.Errorf("healthz must stay open, got %d", code)
	}

	req, _ := http.NewRequest("GET", srv.URL+"/api/progress", nil)
	req.SetBasicAuth("runner", "s3cret")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Errorf("with credentials = %d, want 200", res.StatusCode)
	}
}

func TestStaticFiles(t *testing.T) {
	srv := newTestServer(t, "")
	res, err := srv.Client().Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "SC25K") {
		t.Fatalf("index = %d %q", res.StatusCode, body)
	}
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("missing CSP header: %q", csp)
	}

	res, err = srv.Client().Post(srv.URL+"/", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 405 {
		t.Errorf("POST / = %d, want 405", res.StatusCode)
	}
}
