package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/fixed"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/gatekeeper"
)

func TestPrimeRESTLifecycle(t *testing.T) {
	gk := gatekeeper.NewGatekeeper(nil, 64)
	srv := NewServer(gk)
	h := srv.Handler()

	// 1. Healthz
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}

	// 2. Create account with $200K RLUSD
	acct := domain.Account{
		ID:   "desk_1",
		Name: "Desk 1",
		Collaterals: []domain.Collateral{
			{Asset: domain.AssetRLUSD, QuantityMicros: 200_000 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(1)},
		},
	}
	doJSON(t, h, http.MethodPost, "/v1/prime/accounts", acct, http.StatusCreated)

	// 3. Approved order
	inst := domain.Instrument{ID: "BTC-PERP", Type: domain.InstrumentPerp, BaseAsset: domain.AssetBTC, QuoteAsset: domain.AssetRLUSD, BaseMarginBps: 1200}
	doJSON(t, h, http.MethodPost, "/v1/prime/pretrade-check", gatekeeper.PreTradeOrderRequest{
		OrderID: "o1", AccountID: "desk_1", Instrument: inst,
		DeltaQtyMicros: 10 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000), Commit: true,
	}, http.StatusOK)

	// 4. Rejected order (IM breach -> 422)
	doJSON(t, h, http.MethodPost, "/v1/prime/pretrade-check", gatekeeper.PreTradeOrderRequest{
		OrderID: "o2", AccountID: "desk_1", Instrument: inst,
		DeltaQtyMicros: 10 * fixed.ScaleUSD, MarkPriceMicros: fixed.USD(100_000), Commit: true,
	}, http.StatusUnprocessableEntity)

	// 5. Verify live margin snapshot
	doJSON(t, h, http.MethodGet, "/v1/prime/accounts/desk_1/margin", nil, http.StatusOK)

	// 6. Verify Prometheus metrics
	recM := httptest.NewRecorder()
	h.ServeHTTP(recM, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !bytes.Contains(recM.Body.Bytes(), []byte("prime_pretrade_allowed_total 1")) ||
		!bytes.Contains(recM.Body.Bytes(), []byte("prime_pretrade_rejected_total 1")) {
		t.Fatalf("unexpected metrics output: %s", recM.Body.String())
	}

	// 7. Verify multilateral netting compression endpoint
	recN := doJSON(t, h, http.MethodPost, "/v1/prime/netting/compress", map[string]any{
		"asset": "RLUSD",
		"obligations": []map[string]any{
			{"from": "A", "to": "B", "asset": "RLUSD", "amount_micros": fixed.USD(10_000)},
			{"from": "B", "to": "C", "asset": "RLUSD", "amount_micros": fixed.USD(10_000)},
			{"from": "C", "to": "A", "asset": "RLUSD", "amount_micros": fixed.USD(10_000)},
		},
	}, http.StatusOK)
	if !bytes.Contains(recN.Body.Bytes(), []byte(`"conservation_verified":true`)) ||
		!bytes.Contains(recN.Body.Bytes(), []byte(`"volume_compression_bps":10000`)) {
		t.Fatalf("unexpected netting response: %s", recN.Body.String())
	}
}

func doJSON(t *testing.T, h http.Handler, method, path string, body any, wantCode int) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != wantCode {
		t.Fatalf("%s %s: expected %d, got %d (body: %s)", method, path, wantCode, rec.Code, rec.Body.String())
	}
	return rec
}
