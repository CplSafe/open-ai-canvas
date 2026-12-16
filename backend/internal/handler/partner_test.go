package handler

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"yingce/backend/internal/database"
	"yingce/backend/internal/model"
	"yingce/backend/internal/repository"
	"yingce/backend/internal/service"
)

func TestPartnerRouteScopesAndCredits(t *testing.T) {
	db, err := database.Open(database.Config{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "partner.db") + "?_busy_timeout=5000&_journal_mode=WAL"})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	if err := database.MigrateSchema(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.User{ID: "admin", Username: "admin", Role: model.UserRoleAdmin, Status: model.UserStatusActive}).Error; err != nil {
		t.Fatal(err)
	}
	svc := service.New(repository.New(db), t.TempDir())
	ConfigureRuntime(svc)
	defer func() { ConfigureRuntime(nil); svc.Close() }()
	const path = "/api/partner/v1/users/u1"
	gen, credit := strings.Repeat("g", 40), strings.Repeat("r", 40)
	digest := func(token string) string { v := sha256.Sum256([]byte(token)); return hex.EncodeToString(v[:]) }
	t.Setenv("CANVAS_PARTNER_ID", "first")
	t.Setenv("CANVAS_PARTNER_KEY_SHA256", "")
	t.Setenv("CANVAS_PARTNER_RECHARGE_KEY_SHA256", digest(credit))
	off := gin.New()
	registerPartnerRoutes(off.Group("/api"), svc)
	if len(off.Routes()) != 0 {
		t.Fatal("registered without generation credential")
	}
	t.Setenv("CANVAS_PARTNER_KEY_SHA256", digest(gen))
	router := gin.New()
	registerPartnerRoutes(router.Group("/api"), svc)
	call := func(method, route, key, body string, want int, headers ...string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, route, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		for _, h := range headers {
			req.Header.Add(h, "forbidden")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", method, route, rec.Code, want, rec.Body.String())
		}
		var res struct {
			Code int
			Data map[string]any
		}
		if json.Unmarshal(rec.Body.Bytes(), &res) != nil || (res.Code == 0) != (want == 200) {
			t.Fatal(rec.Body.String())
		}
		return res.Data
	}
	call(http.MethodPut, path, "", "", 401, "Cookie")
	call("PUT", path, credit, "", 401)
	call("PUT", path, gen, "", 403, "Origin")
	call("PUT", path, gen, "", 403, "Cookie")
	call("PUT", path, gen, "", 403, "Sec-Fetch-Site")
	call("GET", path, gen, "", 404)
	u := call("PUT", path, gen, "", 200, "Sec-Fetch-Mode")
	if u["externalId"] != "u1" || len(u) != 3 {
		t.Fatalf("unexpected identity: %v", u)
	}
	call("PUT", path, gen, "", 200)
	call("GET", path+"/balance", credit, "", 401)
	order := path + "/recharges/bill-1"
	const grant = `{"amountMicrocredits":3600000}`
	call("PUT", order, gen, grant, 401)
	call("PUT", order, credit, `{"amountMicrocredits":1.1}`, 400)
	call("PUT", order, credit, `{"amountMicrocredits":1,"userId":"admin"}`, 400)
	call("PUT", order, credit, grant+grant, 400)
	receipt := call("PUT", order, credit, grant, 200)
	for _, verb := range []string{"PUT", "GET"} {
		if call(verb, order, credit, grant, 200)["ledgerId"] != receipt["ledgerId"] {
			t.Fatal("duplicate grant")
		}
	}
	call("PUT", order, credit, `{"amountMicrocredits":1}`, 409)
	if call("GET", path+"/balance", gen, "", 200)["availableMicrocredits"] != float64(3600000) {
		t.Fatal("credited twice")
	}
	if call("GET", path+"/ledger?limit=1", gen, "", 200)["total"] != float64(1) {
		t.Fatal("unexpected number of entries")
	}
	call("GET", path+"/ledger?limit=101", gen, "", 400)
	call("POST", path+"/quotes", gen, `{"kind":"image","config":{"url":"invalid"}}`, 400)
	call("POST", path+"/tasks", gen, `{}`, 400)
	call("GET", path+"/tasks/unknown", gen, "", 404)
	t.Setenv("CANVAS_PARTNER_RECHARGE_KEY_SHA256", digest(gen))
	same := gin.New()
	registerPartnerRoutes(same.Group("/api"), svc)
	for _, route := range same.Routes() {
		if strings.Contains(route.Path, "recharges") {
			t.Fatal("reused key should disable recharges")
		}
	}
}
