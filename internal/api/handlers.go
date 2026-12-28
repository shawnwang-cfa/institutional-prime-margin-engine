package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/domain"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/gatekeeper"
	"github.com/shawnwang-cfa/institutional-prime-margin-engine/internal/netting"
)

// Server exposes the sharded pre-trade risk gatekeeper over HTTP/JSON.
type Server struct {
	gk  *gatekeeper.Gatekeeper
	mux *http.ServeMux
}

func NewServer(gk *gatekeeper.Gatekeeper) *Server {
	s := &Server{
		gk:  gk,
		mux: http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)
	s.mux.HandleFunc("GET /metrics", s.handleMetrics)
	s.mux.HandleFunc("POST /v1/prime/accounts", s.handleUpsertAccount)
	s.mux.HandleFunc("GET /v1/prime/accounts/{id}/margin", s.handleGetMargin)
	s.mux.HandleFunc("POST /v1/prime/pretrade-check", s.handlePreTradeCheck)
	s.mux.HandleFunc("POST /v1/prime/netting/compress", s.handleNettingCompress)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "institutional-prime-margin-engine",
		"version": "v0.2.0",
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	st := s.gk.GetStats()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	var b strings.Builder
	fmt.Fprintf(&b, "# TYPE prime_accounts_total gauge\nprime_accounts_total %d\n", st.AccountsTotal)
	fmt.Fprintf(&b, "# TYPE prime_pretrade_allowed_total counter\nprime_pretrade_allowed_total %d\n", st.AllowedTotal)
	fmt.Fprintf(&b, "# TYPE prime_pretrade_rejected_total counter\nprime_pretrade_rejected_total %d\n", st.RejectedTotal)
	fmt.Fprintf(&b, "# TYPE prime_pretrade_reduce_only_allowed_total counter\nprime_pretrade_reduce_only_allowed_total %d\n", st.ReduceOnlyAllowed)
	fmt.Fprintf(&b, "# TYPE prime_pretrade_warn_75pct_total counter\nprime_pretrade_warn_75pct_total %d\n", st.Warn75PctTotal)
	_, _ = w.Write([]byte(b.String()))
}

func (s *Server) handleUpsertAccount(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var acct domain.Account
	if err := json.Unmarshal(raw, &acct); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid account JSON payload")
		return
	}
	if strings.TrimSpace(acct.ID) == "" {
		writeErr(w, http.StatusBadRequest, "account id is required")
		return
	}
	s.gk.UpsertAccount(acct)
	snap, err := s.gk.MarginSnapshot(acct.ID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, snap)
}

func (s *Server) handleGetMargin(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	snap, err := s.gk.MarginSnapshot(id)
	if err != nil {
		if errors.Is(err, gatekeeper.ErrAccountNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handlePreTradeCheck(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req gatekeeper.PreTradeOrderRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid pre-trade order JSON payload")
		return
	}
	decision, err := s.gk.CheckOrder(req)
	if err != nil {
		switch {
		case errors.Is(err, gatekeeper.ErrAccountNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		case errors.Is(err, gatekeeper.ErrInvalidOrder):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	code := http.StatusOK
	if !decision.Allowed {
		code = http.StatusUnprocessableEntity
	}
	writeJSON(w, code, decision)
}

func (s *Server) handleNettingCompress(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var req struct {
		Asset       string               `json:"asset"`
		Obligations []netting.Obligation `json:"obligations"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid netting JSON payload")
		return
	}
	rep, err := netting.Compress(req.Asset, req.Obligations)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func readBody(r *http.Request) ([]byte, error) {
	defer r.Body.Close()
	return io.ReadAll(io.LimitReader(r.Body, 1<<20))
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
