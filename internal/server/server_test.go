package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pedrOfsilveira/sc25kgo/internal/store"
)

func TestMain(m *testing.M) {
	store.SetFastHashingForTests()
	os.Exit(m.Run())
}

// newTestServer starts the app on a temporary database. Unless password (the
// outer Basic Auth gate) is set, it also completes setup, so srv.Client() is
// logged in as the admin "ADMIN" / "secret1".
func newTestServer(t *testing.T, password string) *httptest.Server {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	static := fstest.MapFS{"index.html": {Data: []byte("<h1>SC25K</h1>")}}
	h := New(st, Options{
		Password:  password,
		Static:    static,
		PhotoDir:  filepath.Join(t.TempDir(), "photos"),
		SetupCode: "TEST-CODE",
		Logger:    slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	srv.Client().Jar = jar
	if password == "" {
		if code := call(t, srv, "POST", "/api/auth/setup", `{"name":"admin","password":"secret1","setupCode":"test-code"}`, nil); code != 201 {
			t.Fatalf("setup = %d", code)
		}
	}
	return srv
}

// newClient returns a client with its own cookie jar (a different browser).
func newClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

// call performs a request as srv.Client() (the admin) and decodes a JSON
// response into out (if non-nil).
func call(t *testing.T, srv *httptest.Server, method, path, body string, out any) int {
	t.Helper()
	return callAs(t, srv.Client(), srv, method, path, body, out)
}

// callAs is call with an explicit client.
func callAs(t *testing.T, c *http.Client, srv *httptest.Server, method, path, body string, out any) int {
	t.Helper()
	req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.Do(req)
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

	req, _ := http.NewRequest("GET", srv.URL+"/api/auth/state", nil)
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

func TestAuthFlow(t *testing.T) {
	srv := newTestServer(t, "")
	anon := newClient()

	var state struct {
		NeedsSetup bool           `json:"needsSetup"`
		User       *store.Profile `json:"user"`
	}
	callAs(t, anon, srv, "GET", "/api/auth/state", "", &state)
	if state.NeedsSetup || state.User != nil {
		t.Errorf("anonymous state = %+v", state)
	}
	if code := callAs(t, anon, srv, "GET", "/api/progress", "", nil); code != 401 {
		t.Errorf("anonymous /api/progress = %d, want 401", code)
	}
	if code := callAs(t, anon, srv, "POST", "/api/auth/setup", `{"name":"x","password":"secret2","setupCode":"nope"}`, nil); code != 403 {
		t.Errorf("setup with a wrong code = %d, want 403", code)
	}
	if code := callAs(t, anon, srv, "POST", "/api/auth/setup", `{"name":"x","password":"secret2","setupCode":"TEST-CODE"}`, nil); code != 400 {
		t.Errorf("second setup with the right code = %d, want 400 (already done)", code)
	}
	if code := callAs(t, anon, srv, "POST", "/api/auth/login", `{"name":"admin","password":"wrong!!"}`, nil); code != 401 {
		t.Errorf("bad password = %d, want 401", code)
	}
	if code := callAs(t, anon, srv, "POST", "/api/auth/login", `{"name":"admin","password":"secret1"}`, nil); code != 200 {
		t.Fatalf("login = %d", code)
	}
	callAs(t, anon, srv, "GET", "/api/auth/state", "", &state)
	if state.User == nil || state.User.Name != "ADMIN" {
		t.Errorf("logged-in state = %+v", state)
	}
	if code := callAs(t, anon, srv, "POST", "/api/auth/logout", "", nil); code != 204 {
		t.Errorf("logout = %d", code)
	}
	if code := callAs(t, anon, srv, "GET", "/api/progress", "", nil); code != 401 {
		t.Errorf("after logout = %d, want 401", code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	srv := newTestServer(t, "")
	anon := newClient()
	for i := 0; i < maxLoginFailures; i++ {
		callAs(t, anon, srv, "POST", "/api/auth/login", `{"name":"admin","password":"nope!!"}`, nil)
	}
	// Even the right password is refused while blocked.
	if code := callAs(t, anon, srv, "POST", "/api/auth/login", `{"name":"admin","password":"secret1"}`, nil); code != 429 {
		t.Errorf("after %d failures = %d, want 429", maxLoginFailures, code)
	}
}

func TestPlayersAndRanking(t *testing.T) {
	srv := newTestServer(t, "")

	var ana store.Profile
	if code := call(t, srv, "POST", "/api/users", `{"name":"ana","password":"secret2"}`, &ana); code != 201 || ana.IsAdmin {
		t.Fatalf("create user = %d %+v", code, ana)
	}
	if code := call(t, srv, "POST", "/api/users", `{"name":"Ana","password":"secret3"}`, nil); code != 400 {
		t.Errorf("duplicate name = %d, want 400", code)
	}

	anaClient := newClient()
	if code := callAs(t, anaClient, srv, "POST", "/api/auth/login", `{"name":"ana","password":"secret2"}`, nil); code != 200 {
		t.Fatalf("ana login = %d", code)
	}
	if code := callAs(t, anaClient, srv, "GET", "/api/users", "", nil); code != 403 {
		t.Errorf("non-admin /api/users = %d, want 403", code)
	}
	var created struct {
		Run store.RunRecord `json:"run"`
	}
	callAs(t, anaClient, srv, "POST", "/api/runs", `{"stageId":1,"status":"completed"}`, &created)

	// The admin doesn't see Ana's runs or photos, but sees her in the ranking.
	var runs []store.RunRecord
	call(t, srv, "GET", "/api/runs", "", &runs)
	if len(runs) != 0 {
		t.Errorf("admin sees %d of ana's runs", len(runs))
	}
	if code := call(t, srv, "GET", "/api/runs/"+strconv.Itoa(created.Run.ID)+"/photo", "", nil); code != 404 {
		t.Errorf("admin reading ana's photo = %d, want 404", code)
	}
	var ranking []store.RankEntry
	call(t, srv, "GET", "/api/ranking", "", &ranking)
	if len(ranking) != 2 || ranking[0].Name != "ANA" || ranking[0].XP != 115 {
		t.Errorf("ranking = %+v", ranking)
	}

	// Password reset logs Ana out; deleting her removes her from the ranking.
	path := "/api/users/" + strconv.Itoa(ana.ID)
	if code := call(t, srv, "PUT", path+"/password", `{"password":"newpass1"}`, nil); code != 204 {
		t.Errorf("reset password = %d", code)
	}
	if code := callAs(t, anaClient, srv, "GET", "/api/progress", "", nil); code != 401 {
		t.Errorf("ana still logged in after reset = %d", code)
	}
	if code := call(t, srv, "DELETE", "/api/users/1", "", nil); code != 400 {
		t.Errorf("admin deleting self = %d, want 400", code)
	}
	if code := call(t, srv, "DELETE", path, "", nil); code != 204 {
		t.Errorf("delete ana = %d", code)
	}
	call(t, srv, "GET", "/api/ranking", "", &ranking)
	if len(ranking) != 1 {
		t.Errorf("ranking after delete = %+v", ranking)
	}
}

func TestCrossOriginBlocked(t *testing.T) {
	srv := newTestServer(t, "")
	req, _ := http.NewRequest("POST", srv.URL+"/api/runs", strings.NewReader(`{"stageId":1,"status":"completed"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example")
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 403 {
		t.Errorf("cross-origin POST = %d, want 403", res.StatusCode)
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

func TestSetupCode(t *testing.T) {
	if c := newSetupCode(); len(c) != 9 || c[4] != '-' || strings.ContainsAny(c, "01IO") {
		t.Errorf("setup code %q has the wrong shape", c)
	}
	if newSetupCode() == newSetupCode() {
		t.Error("setup codes must be random")
	}
	s := &Server{opts: Options{SetupCode: "K7QM-2XDP"}}
	for _, ok := range []string{"K7QM-2XDP", "k7qm2xdp", " k7qm 2xdp "} {
		if !s.checkSetupCode(ok) {
			t.Errorf("%q rejected", ok)
		}
	}
	for _, bad := range []string{"", "K7QM-2XDQ", "K7QM"} {
		if s.checkSetupCode(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestShopAPI(t *testing.T) {
	srv := newTestServer(t, "")
	call(t, srv, "POST", "/api/runs", `{"stageId":1,"status":"completed"}`, nil) // admin: 115 XP
	var ana store.Profile
	call(t, srv, "POST", "/api/users", `{"name":"ana","password":"secret2"}`, &ana)
	anaClient := newClient()
	callAs(t, anaClient, srv, "POST", "/api/auth/login", `{"name":"ana","password":"secret2"}`, nil)

	var offer store.Offer
	if code := callAs(t, anaClient, srv, "POST", "/api/shop/offers", `{"recipientId":1,"title":"Movie night","price":100}`, &offer); code != 201 {
		t.Fatalf("create offer = %d", code)
	}
	path := "/api/shop/offers/" + strconv.Itoa(offer.ID)

	if code := callAs(t, anaClient, srv, "POST", path+"/buy", "", nil); code != 404 {
		t.Errorf("creator buying own offer = %d, want 404", code)
	}
	var bought struct {
		Offer  store.Offer  `json:"offer"`
		Wallet store.Wallet `json:"wallet"`
	}
	if code := call(t, srv, "POST", path+"/buy", "", &bought); code != 200 || bought.Wallet.Balance != 15 {
		t.Fatalf("buy = %d %+v", code, bought)
	}
	var e map[string]string
	if code := call(t, srv, "POST", path+"/buy", "", &e); code != 400 {
		t.Errorf("buy twice = %d, want 400", code)
	}

	var shop store.Shop
	call(t, srv, "GET", "/api/shop", "", &shop)
	if shop.Wallet.Spent != 100 || len(shop.ForMe) != 1 || shop.ForMe[0].PurchasedAt == nil {
		t.Errorf("admin shop = %+v", shop)
	}
	if code := callAs(t, anaClient, srv, "DELETE", path, "", nil); code != 400 {
		t.Errorf("deleting a bought offer = %d, want 400", code)
	}
	if code := callAs(t, newClient(), srv, "GET", "/api/shop", "", nil); code != 401 {
		t.Errorf("anonymous shop = %d, want 401", code)
	}
}
