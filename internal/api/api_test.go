package api_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/vnay92/sameseed/internal/api"
	"github.com/vnay92/sameseed/internal/store/memory"
	"github.com/vnay92/sameseed/internal/wallet"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

type seqIDs struct{ n int }

func (g *seqIDs) NewID() string { g.n++; return fmt.Sprintf("t-%04d", g.n) }

func newTestApp() *fiber.App {
	svc := wallet.NewWithMode(
		memory.New(),
		fixedClock{t: time.Date(2026, 8, 3, 10, 0, 0, 0, time.UTC)},
		&seqIDs{},
		false, // handler tests run against the original (buggy) paths — and pass
	)
	app := fiber.New()
	api.New(svc).Register(app)
	return app
}

func doJSON(t *testing.T, app *fiber.App, method, path, body string, headers map[string]string) (int, map[string]any) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var parsed map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &parsed); err != nil {
			t.Fatalf("bad JSON %q: %v", raw, err)
		}
	}
	return resp.StatusCode, parsed
}

func createAccount(t *testing.T, app *fiber.App) string {
	t.Helper()
	status, body := doJSON(t, app, "POST", "/accounts", "", nil)
	if status != fiber.StatusCreated {
		t.Fatalf("create account: status %d", status)
	}
	return body["id"].(string)
}

func TestCreateAndGetAccount(t *testing.T) {
	app := newTestApp()
	id := createAccount(t, app)

	status, body := doJSON(t, app, "GET", "/accounts/"+id, "", nil)
	if status != fiber.StatusOK {
		t.Fatalf("get: status %d", status)
	}
	if body["balance"].(float64) != 0 {
		t.Fatalf("balance = %v, want 0", body["balance"])
	}

	status, _ = doJSON(t, app, "GET", "/accounts/acc-nope", "", nil)
	if status != fiber.StatusNotFound {
		t.Fatalf("unknown account: status %d, want 404", status)
	}
}

func TestCreditDebitFlow(t *testing.T) {
	app := newTestApp()
	id := createAccount(t, app)

	status, body := doJSON(t, app, "POST", "/accounts/"+id+"/credit", `{"amount":1000}`,
		map[string]string{"Idempotency-Key": "op-1"})
	if status != fiber.StatusOK {
		t.Fatalf("credit: status %d (%v)", status, body)
	}
	if body["kind"] != "credit" || body["amount"].(float64) != 1000 {
		t.Fatalf("bad credit txn: %v", body)
	}

	status, _ = doJSON(t, app, "POST", "/accounts/"+id+"/debit", `{"amount":400}`,
		map[string]string{"Idempotency-Key": "op-2"})
	if status != fiber.StatusOK {
		t.Fatalf("debit: status %d", status)
	}

	_, acc := doJSON(t, app, "GET", "/accounts/"+id, "", nil)
	if acc["balance"].(float64) != 600 {
		t.Fatalf("balance = %v, want 600", acc["balance"])
	}
}

func TestDebitInsufficientFunds(t *testing.T) {
	app := newTestApp()
	id := createAccount(t, app)
	doJSON(t, app, "POST", "/accounts/"+id+"/credit", `{"amount":100}`, nil)

	status, body := doJSON(t, app, "POST", "/accounts/"+id+"/debit", `{"amount":500}`, nil)
	if status != fiber.StatusUnprocessableEntity {
		t.Fatalf("status %d, want 422 (%v)", status, body)
	}
}

func TestRefundFlow(t *testing.T) {
	app := newTestApp()
	id := createAccount(t, app)
	doJSON(t, app, "POST", "/accounts/"+id+"/credit", `{"amount":1000}`, nil)
	_, debit := doJSON(t, app, "POST", "/accounts/"+id+"/debit", `{"amount":300}`, nil)
	debitID := debit["id"].(string)

	status, refund := doJSON(t, app, "POST", "/transactions/"+debitID+"/refund", "",
		map[string]string{"Idempotency-Key": "refund-1"})
	if status != fiber.StatusOK {
		t.Fatalf("refund: status %d (%v)", status, refund)
	}
	if refund["refunds_txn_id"] != debitID {
		t.Fatalf("refund points at %v, want %s", refund["refunds_txn_id"], debitID)
	}

	// Second refund of the same debit → 409.
	status, _ = doJSON(t, app, "POST", "/transactions/"+debitID+"/refund", "", nil)
	if status != fiber.StatusConflict {
		t.Fatalf("second refund: status %d, want 409", status)
	}

	// Refunding a credit → 422. Refunding an unknown txn → 404.
	_, credit := doJSON(t, app, "POST", "/accounts/"+id+"/credit", `{"amount":50}`, nil)
	status, _ = doJSON(t, app, "POST", "/transactions/"+credit["id"].(string)+"/refund", "", nil)
	if status != fiber.StatusUnprocessableEntity {
		t.Fatalf("refund a credit: status %d, want 422", status)
	}
	status, _ = doJSON(t, app, "POST", "/transactions/t-nope/refund", "", nil)
	if status != fiber.StatusNotFound {
		t.Fatalf("refund unknown: status %d, want 404", status)
	}
}

func TestBadRequests(t *testing.T) {
	app := newTestApp()
	id := createAccount(t, app)

	status, _ := doJSON(t, app, "POST", "/accounts/"+id+"/credit", `{"amount":`, nil)
	if status != fiber.StatusBadRequest {
		t.Fatalf("malformed JSON: status %d, want 400", status)
	}
	status, _ = doJSON(t, app, "POST", "/accounts/"+id+"/credit", `{"amount":0}`, nil)
	if status != fiber.StatusBadRequest {
		t.Fatalf("zero amount: status %d, want 400", status)
	}
	status, _ = doJSON(t, app, "POST", "/accounts/"+id+"/debit", `{"amount":-5}`, nil)
	if status != fiber.StatusBadRequest {
		t.Fatalf("negative amount: status %d, want 400", status)
	}
}
